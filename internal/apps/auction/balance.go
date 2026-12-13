/*
 * MIT License
 *
 * Copyright (c) 2026 nuoxi4n, NuoXianTech
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package auction

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"gorm.io/gorm"
)

// 本文件是保存地图时的对局验算, 见 venue.RegisterBalancer
//
// 按推导出的拍卖参数模拟几种阵容的仓库: 人机按地图配置的风格出价, 与对局中相同; 真人按 humanModel 出价。
// 一个拍品的出价不受领先折让影响, 记下每个拍品第一名和第二名的出价, 再按不同的折让重算成交价(多拍品时见 simulate),
// 取参考阵容(4 个真人)的成交价 ÷ 货仓价值最接近目标的折让。入场费也不影响出价, 只平移盈亏,
// 按这个折让求出让参考阵容的真人盈亏等于目标的入场费, 见 solveEntryFee。
//
// 模拟真人只有一种打法, 说明不了人机能不能被钻空子: 有人机的阵容再把 1 号真人换成只在最后一轮出价的狙击(见 sniper)各模拟一遍,
// 统计它的盈亏和便宜货仓里人机出价过高的比例, 见 simulate。

const (
	// balanceRuns 验算时每种阵容模拟的拍品数, 仓库数为它 ÷ 每局拍品数的期望
	balanceRuns = 4000
	// simShards 每种阵容的固定逻辑分片数, 保证并行验算结果与 CPU 核数无关
	simShards = 32
	// discountStep 领先折让的取值间隔, 基点
	discountStep = 100
	// balanceSalt 模拟对局的随机数的第二个种子
	balanceSalt = 0x5851f42d4c957f2d
	// snipeFactor 盲狙在最后一轮的出价 ÷ 别人已公开的最高价, 基点
	snipeFactor = 11000
	// insiderFactor 知情狙击在最后一轮的出价 ÷ 别人已公开的最高价, 基点; 知道货仓值多少, 不怕买贵, 可以多加一些
	insiderFactor = 12500
	// sniperRaise 狙击在加轮时每次加价的幅度, 基点
	sniperRaise = 500
	// cheapShare 价值不到公示期望的这个比例的货仓算便宜货仓, 基点
	cheapShare = 6000
)

// lineup 生成仓库的拍品, 即 *venue.Lineup(见 venueLineup), 测试时可以替换
type lineup interface {
	Count() int // 抽一个仓库的拍品数
	Pick() int  // 按权重抽一种档次
	Tiers() int // 档次的个数, 同 venue.Venue.Lots.Tiers
	Generate(tier int, valueFactor int32) (*venue.Depot, error)
	PieceOdds(tier int, valueFactor int32) []venue.PieceOdds
}

// venueLineup 把 *venue.Lineup 包成 lineup
type venueLineup struct{ l *venue.Lineup }

func (v venueLineup) Count() int { return v.l.Count() }
func (v venueLineup) Pick() int  { return v.l.Pick() }
func (v venueLineup) Tiers() int { return v.l.Tiers() }
func (v venueLineup) Generate(tier int, valueFactor int32) (*venue.Depot, error) {
	return v.l.Tier(tier).Generate(valueFactor)
}
func (v venueLineup) PieceOdds(tier int, valueFactor int32) []venue.PieceOdds {
	return v.l.Tier(tier).PieceOdds(valueFactor)
}

// humanModel 模拟的真人, 行为来自玩法改进的验算器, 参数见 settings.BalanceSettings 的模拟真人
//
//   - 估值: 知道货仓价值但看不准, 每轮的估值为价值 × (1 ± 误差 × [0.35, 1]), 每个拍品偏高或偏低;
//     误差从 SigmaStart 每轮减 SigmaStep × 5 ÷ 轮数(轮数越多每轮减得越少), 不低于 SigmaFloor
//   - 上限: min(估值 × CapFactor, 剩余资金, 预算), 低于起拍价或不高于当前出价时不再加价; 只有规划预算的真人有预算, 同人机的 budget
//   - 别人的公开出价不低于上限时放弃这个拍品
//   - 第 1 轮: JumpChance 的概率按估值的 95% 抢拍, 否则按起拍价试探
//   - 之后: 估值 × 本轮系数 × (1 ± 6%), 第 r 轮的系数为 Stair + 0.1 × (r - 1), 不超过 0.96;
//     别人的公开出价高过自己时追到它之上 5%, 并列加 4%
//   - 加轮: 在当前出价和上限之间加 30%-70%
type humanModel struct {
	SigmaStart float64
	SigmaStep  float64
	SigmaFloor float64
	JumpChance float64
	Stair      float64
	CapFactor  int64 // 基点
	PlanShare  int64 // 规划预算的比例, 基点
	BudgetPace int64 // 规划预算时的预算系数, 基点, 同人机的 BudgetPace
}

// newHumanModel 按设置生成模拟的真人
func newHumanModel(b *settings.BalanceSettings) humanModel {
	f := func(bp int) float64 { return float64(bp) / venue.BasisPoints }
	return humanModel{
		SigmaStart: f(b.HumanSigmaStart),
		SigmaStep:  f(b.HumanSigmaStep),
		SigmaFloor: f(b.HumanSigmaFloor),
		JumpChance: f(b.HumanJumpChance),
		Stair:      f(b.HumanStair),
		CapFactor:  int64(b.HumanCapFactor),
		PlanShare:  int64(b.HumanPlanShare),
		BudgetPace: int64(b.HumanBudgetPace),
	}
}

// humanView 模拟真人出价时看到的: 剩余资金、自己的出价、别人公开出价的最高价, 规划预算时还看后面拍品的期望
type humanView struct {
	carry    int64
	previous int64
	best     int64
	future   int64 // 后面拍品的期望之和, 不规划或最后一个拍品时为 -1
}

// bid 第 round 轮的出价, 0 表示不加价; sign 为 1 时这个拍品估值偏高, -1 时偏低
func (h *humanModel) bid(rule *venue.AuctionRule, round int32, value int64, sign float64, view humanView, rng *rand.Rand) int64 {
	step := h.SigmaStep * 5 / float64(max(rule.Rounds, 1))
	sigma := max(h.SigmaFloor, h.SigmaStart-step*float64(round-1))
	estimate := int64(math.Round(float64(value) * (1 + sign*sigma*(0.35+0.65*rng.Float64()))))
	carry := view.carry
	limit := min(scale(estimate, h.CapFactor), carry)
	if view.future >= 0 && estimate > 0 {
		limit = min(limit, budget(carry, estimate, view.future, h.BudgetPace))
	}
	previous := view.previous
	if limit < rule.StartPrice || limit <= previous || view.best >= limit {
		return 0
	}

	var target int64
	switch {
	case round > rule.Rounds:
		target = previous + scale(limit-previous, between(rng, 3000, 7000))
	case round == 1:
		if rng.Float64() < h.JumpChance {
			target = scale(estimate, 9500)
		}
	default:
		stair := min(0.96, h.Stair+0.1*float64(round-1))
		target = scale(estimate, int64(math.Round(stair*(1+(rng.Float64()*2-1)*0.06)*venue.BasisPoints)))
		switch {
		case view.best > previous:
			target = max(target, scale(view.best+1, venue.BasisPoints+500))
		case view.best > 0 && view.best == previous:
			target = max(target, scale(previous, 10400))
		}
	}
	target = min(max(target, rule.StartPrice), limit)
	if target > previous {
		return target
	}
	return 0
}

// sniper 验算时 1 号座位的真人可以换成的打法: 最后一轮之前都不出价, 最后一轮按别人已公开的最高价 × Factor 出价, 没人出过价时按起拍价;
// 并列加轮时每次再加 sniperRaise
//
// 不知道货仓价值的叫盲狙, 出价只受剩余资金限制: 人机的出价与货仓实际值多少关系不大时, 它不用任何信息就比认真出价赚得多。
// 知道货仓价值的叫知情狙击, 出价不超过卖掉货仓能收回的钱, 不会买亏, 是信息优势的上限。
type sniper struct {
	Factor int64 // 基点
	Keep   int64 // 知道货仓价值时, 卖掉货仓能收回的钱占货仓价值的比例, 基点; 0 表示不知道货仓价值
}

// bid 第 round 轮的出价, 0 表示不加价
func (sn *sniper) bid(rule *venue.AuctionRule, round int32, value int64, view humanView) int64 {
	if round < rule.Rounds {
		return 0
	}
	target := scale(max(view.best, rule.StartPrice), sn.Factor)
	if round > rule.Rounds {
		target = max(scale(view.previous, venue.BasisPoints+sniperRaise), view.previous+1)
	}
	limit := view.carry
	if sn.Keep > 0 {
		limit = min(limit, scale(value, sn.Keep))
	}
	if target = min(target, limit); target < rule.StartPrice || target <= view.previous {
		return 0
	}
	return target
}

// squad 验算的一种阵容, 座位从 1 开始, 真人在前
type squad struct {
	code        string // 见 venue 的 Squad
	human       humanModel
	humans      int
	valueFactor int32                                // 货仓价值系数, 同 venue.Generator.Generate
	bots        []bot.Decider[Observation, Decision] // 出场的风格, 每局每个人机按 picks 的权重选一种
	picks       []int64
	sniper      *sniper // 不为空时 1 号座位的真人换成这种打法, 其余的真人不变
}

// seatSim 模拟仓库中一个座位在验算时另外记的, 资金和出价见 warehouse 的 seat
type seatSim struct {
	planner bool    // 真人是否规划预算
	sign    float64 // 真人对当前拍品的估值偏高(1)还是偏低(-1)
}

// lotSim 一个拍品的模拟结果, 成交价由领先折让决定, 另算
type lotSim struct {
	value    int64
	expected int64   // 按公开信息推断的期望价值, 见 publicLot
	topShare float64 // 最贵一件占货仓价值的比例
	round    int32   // 结束的轮次
	sold     bool
	speed    bool    // 最后一轮之前成交
	top      int64   // 第一名的出价
	second   int64   // 第二名的出价
	early    int64   // 最后一个公开轮次结束时的最高价, 没有公开轮次时为 0
	winner   int16   // 成交者的座位, 没有成交时为 0
	bidCV    float64 // 出过价的人的出价变异系数 ÷ √3(4 个人时的上限), 不到两人出过价时为 0
	appraise int64   // 人机最后的估值之和
	bots     int64   // 人机最后的最高出价, 没有人机或都没出过价时为 0
}

// matchSim 一个仓库的模拟结果
type matchSim struct {
	lots    []lotSim
	carry   [playerCount]int64 // 每个座位结束时的剩余资金
	planner [playerCount]bool  // 每个座位是否是规划预算的真人
	hype    int32              // 结束时的热度, 见 hypeDelta
	hypes   int32              // 热度变动的次数, 即没有成交就结束的轮数
	hot     int32              // 其中变动后火热(不低于 hypeHot)的次数
	cold    int32              // 其中变动后冷清(不高于 hypeCold)的次数
}

// sold 是否至少成交了一个拍品, 是的话入场费不退
func (m *matchSim) sold() bool {
	for i := range m.lots {
		if m.lots[i].sold {
			return true
		}
	}
	return false
}

// warehouseSample 预先生成的一个仓库样本在分片扁平数组中的切片范围
type warehouseSample struct {
	offset int
	count  int
}

// depotShard 一个逻辑分片预生成的全部仓库样本, 供多轮折让和狙击模拟只读复用
type depotShard struct {
	samples   []warehouseSample
	kinds     []int // 各拍品的档次下标
	depots    []*venue.Depot
	topShares []float64
}

// simWorker 每个并行工作协程独享的复算缓冲区, 避免逐局和逐轮堆分配
type simWorker struct {
	s         warehouse
	sims      [playerCount]seatSim
	scans     []int32
	outlines  []Footprint
	hints     []HintView
	items     []DepotItem
	given     []HostHint
	qualities []int16
	pcg       rand.PCG
	rng       *rand.Rand
	randN     func(int64) int64
}

func newSimWorker() *simWorker {
	w := &simWorker{
		s: warehouse{
			Seats:  make([]seat, playerCount),
			Hosted: true,
			sim:    true,
		},
	}
	w.rng = rand.New(&w.pcg)
	w.randN = w.rng.Int64N
	start := time.Unix(0, 0)
	w.s.Clock = func() time.Time {
		return start.Add(time.Duration(w.s.lotRound())*time.Minute + time.Duration(w.rng.Int64N(int64(time.Minute))))
	}
	return w
}

// giveHint 使用当前 worker 复用缓冲生成一条主持人提示并交给 warehouse
func (w *simWorker) giveHint(in *hostInput) {
	in.Round, in.Hype = w.s.lotRound(), w.s.Hype
	if h, ok := makeHint(in, w.randN); ok {
		h.Round = w.s.Round
		in.Given = append(in.Given, h)
		w.s.addHint(publicHint(&h))
	}
}

// balance 对局验算, 见 venue.Balancer: 4 个真人的参考阵容; 开放了排位时加上 2 个真人和 2 个人机, 开放了人机模式时加上 1 个真人和 3 个人机
func balance(tx *gorm.DB, v *venue.Venue, l *venue.Lineup, b *settings.BalanceSettings) (*venue.Balance, error) {
	economy, err := settings.Economy.Load(tx)
	if err != nil {
		return nil, err
	}
	human := newHumanModel(b)
	squads := []squad{{code: venue.SquadHumans, human: human, humans: playerCount, valueFactor: venue.BasisPoints}}
	modes := []struct {
		code        string
		enabled     bool
		humans      int
		valueFactor int32
		weights     []bot.Weight
	}{
		{venue.SquadRanked, v.RankedEnabled, rankedMinHumans, venue.BasisPoints, v.Bots.Ranked},
		{venue.SquadPve, v.PveEnabled, 1, v.Pve.ValueFactor, v.Bots.Pve},
	}
	for _, m := range modes {
		if !m.enabled {
			continue
		}
		candidates, picks, err := bot.Candidates(tx, m.weights)
		if err != nil {
			return nil, err
		}
		sq := squad{code: m.code, human: human, humans: m.humans, valueFactor: m.valueFactor, picks: picks}
		for i := range candidates {
			decide, err := bot.Prepare[Observation, Decision](&candidates[i])
			if err != nil {
				return nil, err
			}
			sq.bots = append(sq.bots, decide)
		}
		squads = append(squads, sq)
	}
	maxDiscount := int32(0)
	if b.LeadDiscountEnabled {
		maxDiscount = int32(b.MaxLeadDiscount)
	}

	// 真人盈亏的目标按一个仓库的期望总价值算, 一局一个拍品时就是一个货仓的期望价值
	seatEV := scale(v.WarehouseMean(), int64(b.TargetSeatEV))
	carryFloor := int64(venue.BasisPoints)
	if !v.Lots.Single() {
		carryFloor = int64(b.BotCarryFloor)
	}
	return simulate(v, func(seed uint64) lineup { return venueLineup{l.Seeded(seed)} }, squads, simConfig{
		sellFee: int32(economy.SellFeeRate), maxDiscount: maxDiscount, seatEV: seatEV, carryFloor: carryFloor, hypeDecay: int64(b.HypeLotDecay),
	})
}

// simConfig 验算的参数
type simConfig struct {
	sellFee     int32 // 出售手续费率, 基点
	maxDiscount int32 // 领先折让上限, 基点
	seatEV      int64 // 参考阵容中每个真人席位每局的盈亏目标
	carryFloor  int64 // 人机带入资金的下限, BotCarry 的基点
	hypeDecay   int64 // 每个拍品开场时热度向开局热度回落的比例, 基点
}

// shardSeed 为阵容的每个固定逻辑分片生成确定性种子, 与运行环境的 CPU 核数无关
func shardSeed(seed uint64, shard int) uint64 {
	return seed*0x9e3779b97f4a7c15 + uint64(shard+1)*0xbf58476d1ce4e5b9
}

// sumPicks 校验人机风格权重并返回总和, 与 loot.PickIndexWith 规则一致
func sumPicks(picks []int64) int64 {
	var total int64
	for _, w := range picks {
		if w <= 0 || total > math.MaxInt64-w {
			panic(fmt.Sprintf("auction: invalid weights %v", picks))
		}
		total += w
	}
	if total == 0 {
		panic("auction: empty weights")
	}
	return total
}

// pickBotIndex 按权重抽取人机风格下标, 直接使用 *rand.Rand 避免闭包分配
func pickBotIndex(picks []int64, total int64, rng *rand.Rand) int {
	if len(picks) == 1 {
		return 0
	}
	n := rng.Int64N(total)
	for i, w := range picks {
		if n < w {
			return i
		}
		n -= w
	}
	panic("auction: unreachable")
}

// shardCounts 把 warehouses 个仓库确定性地均匀分配到 numShards 个固定分片
func shardCounts(warehouses, numShards int) []int {
	counts := make([]int, numShards)
	base, rem := warehouses/numShards, warehouses%numShards
	for s := range numShards {
		counts[s] = base
		if s < rem {
			counts[s]++
		}
	}
	return counts
}

// generateDepotShard 生成一个逻辑分片的全部仓库拍品样本并预计算 topShare
func generateDepotShard(source lineup, valueFactor int32, bidCurrency string, count int, meanLots float64) depotShard {
	estLots := max(int(math.Ceil(float64(count)*meanLots)), count)
	sh := depotShard{
		samples:   make([]warehouseSample, 0, count),
		kinds:     make([]int, 0, estLots),
		depots:    make([]*venue.Depot, 0, estLots),
		topShares: make([]float64, 0, estLots),
	}
	for range count {
		lotCount := source.Count()
		offset := len(sh.kinds)
		fit := true
		for range lotCount {
			k := source.Pick()
			depot, err := source.Generate(k, valueFactor)
			if err != nil {
				fit = false
				break
			}
			sh.kinds = append(sh.kinds, k)
			sh.depots = append(sh.depots, depot)
			var share float64
			if depot.Value > 0 {
				var top int64
				for _, piece := range depot.Pieces {
					if piece.SellCurrency == bidCurrency {
						top = max(top, piece.SellPrice)
					}
				}
				share = float64(top) / float64(depot.Value)
			}
			sh.topShares = append(sh.topShares, share)
		}
		if !fit {
			sh.kinds = sh.kinds[:offset]
			sh.depots = sh.depots[:offset]
			sh.topShares = sh.topShares[:offset]
			continue
		}
		sh.samples = append(sh.samples, warehouseSample{offset: offset, count: lotCount})
	}
	return sh
}

// mergeShardMatches 按分片顺序合并为单个连续切片, 保持严格确定性
func mergeShardMatches(shards [][]matchSim) []matchSim {
	total := 0
	for _, s := range shards {
		total += len(s)
	}
	merged := make([]matchSim, 0, total)
	for _, s := range shards {
		merged = append(merged, s...)
	}
	return merged
}

// simulate 模拟各阵容的仓库, 第一种为参考阵容; 在 [0, maxDiscount] 中求出领先折让写入 v.Auction.LeadDiscount,
// 再求出让参考阵容的真人盈亏等于 seatEV 的入场费写入 v.Auction.EntryFee, 返回各阵容按这个折让和入场费的结果
//
// 多拍品时成交价决定了后面拍品的剩余资金, 出价和折让有关: 仅对参考阵容按折让上限的一半起最多迭代三遍(折让收敛或单拍品时提前结束),
// 求出折让后再用最终折让并行模拟其余有人机的阵容和两遍狙击(见 sniper), 每种阵容只生成一次货仓样本供后续复用,
// 相同的输入在任意 CPU 核数下都得到完全相同的结果。
func simulate(v *venue.Venue, source func(seed uint64) lineup, squads []squad, cfg simConfig) (*venue.Balance, error) {
	if len(squads) == 0 {
		return &venue.Balance{Target: venue.BasisPoints - cfg.sellFee}, nil
	}
	tiers := v.Lots.Tiers
	target := venue.BasisPoints - cfg.sellFee
	meanLots := v.Lots.MeanCount()
	warehouses := int(math.Ceil(balanceRuns / meanLots))
	numShards := min(simShards, max(warehouses, 1))
	counts := shardCounts(warehouses, numShards)

	// 按 valueFactor 缓存每个档次的公开分布和预计算估值模型, 避免重复构建
	oddsSource := source(1)
	publicByFactor := make(map[int32][]publicLot, 2)
	squadPublic := make([][]publicLot, len(squads))
	pickTotals := make([]int64, len(squads))
	for i := range squads {
		vf := squads[i].valueFactor
		pub, ok := publicByFactor[vf]
		if !ok {
			pub = publicLots(tiers, oddsSource, vf)
			publicByFactor[vf] = pub
		}
		squadPublic[i] = pub
		if squads[i].humans < playerCount {
			pickTotals[i] = sumPicks(squads[i].picks)
		}
	}

	// 第一阶段: 并行预生成所有阵容 × 所有逻辑分片的仓库样本, 每种阵容的货仓只生成一次
	depotShards := make([][]depotShard, len(squads))
	type depotTask struct {
		squad int
		shard int
	}
	depotTasks := make([]depotTask, 0, len(squads)*numShards)
	for i := range squads {
		depotShards[i] = make([]depotShard, numShards)
		for s := range numShards {
			depotTasks = append(depotTasks, depotTask{squad: i, shard: s})
		}
	}
	runParallel(len(depotTasks), func(i int) {
		t := depotTasks[i]
		seed := shardSeed(uint64(t.squad+1), t.shard)
		depotShards[t.squad][t.shard] = generateDepotShard(
			source(seed), squads[t.squad].valueFactor, v.BidCurrency, counts[t.shard], meanLots,
		)
	})

	// 第二阶段: 仅在参考阵容(squads[0])上迭代求解领先折让; 单拍品或折让已收敛时直接结束
	discount := cfg.maxDiscount / 2 / discountStep * discountStep
	maxPasses := 3
	if v.Lots.Single() {
		maxPasses = 1
	}
	var refMatches []matchSim
	refShards := make([][]matchSim, numShards)
	refErrs := make([]error, numShards)
	for range maxPasses {
		v.Auction.LeadDiscount = discount
		tierRules := buildTierRules(v, tiers)
		runWorkers(numShards, newSimWorker, func(w *simWorker, s int) {
			refShards[s], refErrs[s] = squads[0].playShard(
				w, v, tierRules, squadPublic[0], &depotShards[0][s], shardSeed(1, s), pickTotals[0], cfg,
			)
		})
		for _, err := range refErrs {
			if err != nil {
				return nil, err
			}
		}
		refMatches = mergeShardMatches(refShards)
		next := solveDiscount(refMatches, v.Auction, target, cfg.maxDiscount)
		if next == discount {
			break
		}
		discount = next
	}

	v.Auction.LeadDiscount = discount
	v.Auction.EntryFee = solveEntryFee(&squads[0], refMatches, v.Auction, cfg.sellFee, cfg.seatEV)

	// 第三阶段: 用最终折让一次并行执行所有剩余阵容(普通 + 盲狙 + 知情狙击)的全部逻辑分片
	type runKind uint8
	const (
		runNormal runKind = iota
		runBlind
		runInsider
	)
	type simJob struct {
		squad  int
		kind   runKind
		sq     squad
		shards [][]matchSim
		errs   []error
	}
	var jobs []simJob
	for i := range squads {
		if i > 0 {
			jobs = append(jobs, simJob{
				squad: i, kind: runNormal, sq: squads[i],
				shards: make([][]matchSim, numShards), errs: make([]error, numShards),
			})
		}
		if squads[i].humans > 0 && squads[i].humans < playerCount {
			blindSq := squads[i]
			blindSq.sniper = &sniper{Factor: snipeFactor}
			jobs = append(jobs, simJob{
				squad: i, kind: runBlind, sq: blindSq,
				shards: make([][]matchSim, numShards), errs: make([]error, numShards),
			})
			insiderSq := squads[i]
			insiderSq.sniper = &sniper{Factor: insiderFactor, Keep: int64(venue.BasisPoints - cfg.sellFee)}
			jobs = append(jobs, simJob{
				squad: i, kind: runInsider, sq: insiderSq,
				shards: make([][]matchSim, numShards), errs: make([]error, numShards),
			})
		}
	}

	if len(jobs) > 0 {
		tierRules := buildTierRules(v, tiers)
		totalTasks := len(jobs) * numShards
		runWorkers(totalTasks, newSimWorker, func(w *simWorker, i int) {
			job, shard := &jobs[i/numShards], i%numShards
			seed := shardSeed(uint64(job.squad+1), shard)
			job.shards[shard], job.errs[shard] = job.sq.playShard(
				w, v, tierRules, squadPublic[job.squad], &depotShards[job.squad][shard],
				seed, pickTotals[job.squad], cfg,
			)
		})
		for i := range jobs {
			for _, err := range jobs[i].errs {
				if err != nil {
					return nil, err
				}
			}
		}
	}

	b := &venue.Balance{Runs: len(refMatches), Target: target, Squads: make([]venue.SquadStats, len(squads))}
	b.Squads[0] = squads[0].summarize(refMatches, &v.Auction, cfg.sellFee)
	for i := range jobs {
		job := &jobs[i]
		matches := mergeShardMatches(job.shards)
		stats := &b.Squads[job.squad]
		switch job.kind {
		case runNormal:
			*stats = squads[job.squad].summarize(matches, &v.Auction, cfg.sellFee)
		case runBlind:
			stats.SnipeEV = seatEV(matches, 1, &v.Auction, cfg.sellFee)
			stats.CheapBlocked = cheapBlocked(matches, cfg.sellFee)
		case runInsider:
			stats.InsiderEV = seatEV(matches, 1, &v.Auction, cfg.sellFee)
		}
	}
	return b, nil
}

// buildTierRules 预计算每个档次的拍卖规则
func buildTierRules(v *venue.Venue, tiers []venue.Tier) []venue.AuctionRule {
	rules := make([]venue.AuctionRule, len(tiers))
	for i := range tiers {
		rules[i] = v.Auction.ForTier(&tiers[i].Auction)
	}
	return rules
}

// runParallel 用不超过 GOMAXPROCS 的协程池执行 n 个无状态任务
func runParallel(n int, fn func(i int)) {
	runWorkers(n, func() struct{} { return struct{}{} }, func(_ struct{}, i int) { fn(i) })
}

// runWorkers 用不超过 GOMAXPROCS 的协程池执行 n 个任务, 每个协程独享一个由 init 创建的本地状态
func runWorkers[T any](n int, init func() T, fn func(state T, i int)) {
	if n <= 0 {
		return
	}
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		state := init()
		for i := range n {
			fn(state, i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			state := init()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(state, i)
			}
		}()
	}
	wg.Wait()
}

// seatEV 第 seat 个座位每局(仓库)的平均盈亏, 口径同 summarize 的 SeatEV: 成交价按 rule 的领先折让, 至少成交一个拍品的仓库扣入场费
func seatEV(matches []matchSim, seat int16, rule *venue.AuctionRule, sellFee int32) int64 {
	if len(matches) == 0 {
		return 0
	}
	var total float64
	for i := range matches {
		m := &matches[i]
		for _, l := range m.lots {
			if l.sold && l.winner == seat {
				total += float64(scale(l.value, int64(venue.BasisPoints-sellFee)) - settlePrice(rule, l.top, l.second))
			}
		}
		if m.sold() {
			total -= float64(rule.EntryFee)
		}
	}
	return int64(math.Round(total / float64(len(matches))))
}

// cheapBlocked 便宜货仓(价值不到公示期望的 cheapShare)中, 人机的最高出价不低于卖掉货仓能收回的钱的比例, 基点: 这样的货仓真人拍下只会亏
//
// 只看每局的第一个拍品, 这时人机的资金最足; 用盲狙的那一遍统计, 真人到最后一轮才出价, 人机的出价不受真人影响。
// 值钱的货仓人机出不起价、便宜的又都被它顶到回收价以上时, 真人只有碰上值钱的货仓才拍得到。
func cheapBlocked(matches []matchSim, sellFee int32) int32 {
	var cheap, blocked int
	for i := range matches {
		if len(matches[i].lots) == 0 {
			continue
		}
		l := &matches[i].lots[0]
		if l.value <= 0 || l.value*venue.BasisPoints >= l.expected*cheapShare {
			continue
		}
		cheap++
		if l.bots >= scale(l.value, int64(venue.BasisPoints-sellFee)) {
			blocked++
		}
	}
	if cheap == 0 {
		return 0
	}
	return int32(math.Round(float64(blocked) * venue.BasisPoints / float64(cheap)))
}

// publicLot 一种格子大小的拍品按公开信息能推断出的: 格子大小相同的各档次按权重混合的公示概率、期望价值与预计算估值模型
type publicLot struct {
	grid         venue.Grid
	odds         []venue.PieceOdds
	expected     int64
	model        *oddsModel
	countQuality int16
}

// publicLots 每个档次的拍品在出价时公开能看到的分布: 只知道格子大小, 档次按权重在格子大小相同的档次中推断
func publicLots(tiers []venue.Tier, source lineup, valueFactor int32) []publicLot {
	odds := make([][]venue.PieceOdds, len(tiers))
	for i := range tiers {
		odds[i] = source.PieceOdds(i, valueFactor)
	}
	lots := make([]publicLot, len(tiers))
	byGrid := make(map[venue.Grid]publicLot, len(tiers))
	for i := range tiers {
		grid := tiers[i].Depot.Grid
		if cached, ok := byGrid[grid]; ok {
			lots[i] = cached
			continue
		}
		var weight float64
		for j := range tiers {
			if tiers[j].Depot.Grid == grid {
				weight += float64(tiers[j].Weight)
			}
		}
		var mixed []venue.PieceOdds
		for j := range tiers {
			if tiers[j].Depot.Grid != grid {
				continue
			}
			share := float64(tiers[j].Weight) / weight
			for _, o := range odds[j] {
				o.Count *= share
				mixed = append(mixed, o)
			}
		}
		model := newOddsModel(mixed)
		pub := publicLot{grid: grid, odds: mixed, model: model}
		if model != nil {
			pub.odds = model.kinds
			pub.expected = model.expected
			pub.countQuality = model.countQuality
		} else {
			pub.expected = expectedValue(mixed)
		}
		byGrid[grid] = pub
		lots[i] = pub
	}
	return lots
}

// playShard 在复用缓冲区 w 上模拟一个逻辑分片的全部预生成仓库样本
func (sq *squad) playShard(
	w *simWorker, v *venue.Venue, tierRules []venue.AuctionRule, public []publicLot,
	sh *depotShard, seed uint64, pickTotal int64, cfg simConfig,
) ([]matchSim, error) {
	if len(sh.samples) == 0 {
		return nil, nil
	}
	w.pcg.Seed(seed, balanceSalt)

	matches := make([]matchSim, len(sh.samples))
	lotArena := make([]lotSim, len(sh.depots))
	for i, sample := range sh.samples {
		kinds := sh.kinds[sample.offset : sample.offset+sample.count]
		depots := sh.depots[sample.offset : sample.offset+sample.count]
		topShares := sh.topShares[sample.offset : sample.offset+sample.count]
		lots := lotArena[sample.offset : sample.offset+sample.count]
		m, err := sq.play(w, v, tierRules, public, kinds, depots, topShares, lots, pickTotal, cfg)
		if err != nil {
			return nil, err
		}
		matches[i] = m
	}
	return matches, nil
}

// play 模拟一个仓库, 按对局的规则推进(见 warehouse): 每轮扫出的轮廓见 outlineRounds, 主持人的提示见 playLot;
// 真人带满上限, 人机带 BotCarry × [carryFloor, 100%]; 成交价按 v.Auction 的领先折让从剩余资金扣除
func (sq *squad) play(
	w *simWorker, v *venue.Venue, tierRules []venue.AuctionRule, public []publicLot,
	kinds []int, depots []*venue.Depot, topShares []float64, lots []lotSim, pickTotal int64, cfg simConfig,
) (matchSim, error) {
	rng := w.rng
	s := &w.s
	s.Hosted, s.Hype, s.HypeDecay, s.Round = true, hypeStart, cfg.hypeDecay, 0
	s.firstRound, s.extra, s.contenders = 0, 0, nil
	sims := &w.sims
	for i := range playerCount {
		p := &s.Seats[i]
		*p = seat{Seat: int16(i + 1)}
		sims[i] = seatSim{}
		if i < sq.humans {
			p.Human, p.Carry = true, v.Auction.MaxCarry
			sims[i].planner = len(kinds) > 1 && rng.Int64N(venue.BasisPoints) < sq.human.PlanShare
			continue
		}
		p.Decide, p.Seed = sq.bots[pickBotIndex(sq.picks, pickTotal, rng)], rng.Int64()
		p.Carry = scale(v.Auction.BotCarry, between(rng, cfg.carryFloor, venue.BasisPoints))
	}

	// 提示只有人机看, 模拟的真人知道货仓价值; 没有人机的阵容不用生成
	host := ""
	if v.Host.Enabled && sq.humans < playerCount {
		personas := v.Host.Personas
		if len(personas) == 0 {
			personas = venue.HostPersonas
		}
		host = personas[rng.IntN(len(personas))]
	}

	m := matchSim{lots: lots}
	for lot := range kinds {
		var future int64
		for _, k := range kinds[lot+1:] {
			future += public[k].expected
		}
		k := kinds[lot]
		pub := &public[k]
		spec := lotSpec{
			Rule:      tierRules[k],
			Grid:      pub.grid,
			Odds:      pub.odds,
			Future:    future,
			LotsLeft:  int32(len(kinds) - lot - 1),
			oddsModel: pub.model,
		}
		l, err := sq.playLot(w, v, pub, spec, depots[lot], topShares[lot], host, &m)
		if err != nil {
			return matchSim{}, err
		}
		m.lots[lot] = l
	}
	m.hype = s.Hype
	for i := range playerCount {
		m.carry[i] = s.Seats[i].Carry
		m.planner[i] = sims[i].planner
	}
	return m, nil
}

// playLot 模拟仓库中的一个拍品: 每轮真人按 humanModel 出价(1 号座位换成狙击时见 sniper), 再结束这一轮; 热度的统计记在 m 上
//
// host 为主持人的性格, 不为空时与对局一样在每个规定的轮次开始时给出一条提示(见 makeHint), 交给人机。
func (sq *squad) playLot(
	w *simWorker, v *venue.Venue, pub *publicLot, spec lotSpec,
	depot *venue.Depot, topShare float64, host string, m *matchSim,
) (lotSim, error) {
	rng := w.rng
	s := &w.s
	sims := &w.sims
	rule := &spec.Rule
	pieces := depot.Pieces
	expected := pub.expected
	w.scans = outlineRoundsInto(w.scans, len(pieces), rule, w.randN)
	w.outlines = w.outlines[:0]
	for i, round := range w.scans {
		if round > 0 {
			w.outlines = append(w.outlines, Footprint{X: pieces[i].X, Y: pieces[i].Y, Width: pieces[i].Width, Height: pieces[i].Height, Round: round})
		}
	}
	w.hints = w.hints[:0]
	spec.Outlines, spec.Hints = w.outlines, w.hints
	s.openLot(spec)
	for i := range playerCount {
		sims[i].sign = 1
		if s.Seats[i].Human && rng.IntN(2) == 0 {
			sims[i].sign = -1
		}
	}

	var in hostInput
	if host != "" {
		if cap(w.items) < len(pieces) {
			w.items = make([]DepotItem, len(pieces))
		} else {
			w.items = w.items[:len(pieces)]
		}
		for i, piece := range pieces {
			w.items[i] = DepotItem{OutlineRound: w.scans[i], Quality: piece.Quality, Width: piece.Width, Height: piece.Height, X: piece.X, Y: piece.Y}
		}
		w.given = w.given[:0]
		qualities := hostQualitiesInto(w.qualities, pub.model, w.items)
		if pub.model == nil || len(qualities) != len(pub.model.levels) {
			w.qualities = qualities
		}
		in = hostInput{
			Items:        w.items,
			Value:        depot.Value,
			Expected:     expected,
			Qualities:    qualities,
			CountQuality: pub.countQuality,
			Rule:         &v.Host,
			Persona:      host,
			Given:        w.given,
		}
		w.giveHint(&in)
	}

	l := lotSim{value: depot.Value, expected: expected, topShare: topShare}
	var result verdict
	for {
		round := s.lotRound()
		for i := range sq.humans {
			p := &s.Seats[i]
			if !s.contender(p.Seat) {
				continue
			}
			var best int64
			for j := range s.Seats {
				if j != i && s.Seats[j].shown > best {
					best = s.Seats[j].shown
				}
			}
			view := humanView{carry: p.Carry, previous: p.Bid, best: best, future: -1}
			if sims[i].planner && spec.LotsLeft > 0 {
				view.future = spec.Future
			}
			var amount int64
			if i == 0 && sq.sniper != nil {
				amount = sq.sniper.bid(rule, round, depot.Value, view)
			} else {
				amount = sq.human.bid(rule, round, depot.Value, sims[i].sign, view, rng)
			}
			if amount > p.Bid {
				s.raise(i, amount, s.Clock())
			}
		}
		res := s.closeRound()
		if len(res.Failed) > 0 {
			w.hints = s.lot.Hints[:0]
			if host != "" {
				w.given = in.Given[:0]
			}
			return lotSim{}, res.Failed[0].Err
		}
		if result = res.Verdict; result.Outcome != "" {
			l.round = round
			break
		}
		if res.Hint && host != "" {
			w.giveHint(&in)
		}
		m.hypes++
		if s.Hype >= hypeHot {
			m.hot++
		}
		if s.Hype <= hypeCold {
			m.cold++
		}

		// 前 N-1 轮结束后公开出价, 最后一轮和加轮暗标
		if round < rule.Rounds {
			l.early = 0
			for _, p := range s.Seats {
				l.early = max(l.early, p.shown)
			}
		}
	}
	w.hints = s.lot.Hints[:0]
	if host != "" {
		w.given = in.Given[:0]
	}

	if result.Outcome == OutcomeSold {
		l.sold, l.speed, l.winner = true, l.round < rule.Rounds, result.Winner
		l.top, l.second = s.topBid, s.secondBid
		if l.speed {
			l.early = l.top
		}
	}
	var posBuf [playerCount]float64
	positive := posBuf[:0]
	for _, p := range s.Seats {
		if p.Bid > 0 {
			positive = append(positive, float64(p.Bid))
		}
		if !p.Human {
			l.appraise += p.Estimate
			l.bots = max(l.bots, p.Bid)
		}
	}
	l.bidCV = variation(positive) / math.Sqrt(playerCount-1)
	return l, nil
}

// summarize 按 rule 的领先折让和入场费统计一种阵容的结果, 藏品按扣掉出售手续费后的回收价计
//
// 成交、价格、速胜、离散度、估值和胜率按拍品统计, 盈亏按仓库统计; 仓库盈亏按 rule 的折让重算, 与模拟时的折让不同时剩余资金不重算。
func (sq *squad) summarize(matches []matchSim, rule *venue.AuctionRule, sellFee int32) venue.SquadStats {
	stats := venue.SquadStats{Squad: sq.code, Humans: int32(sq.humans)}
	n := len(matches)
	if n == 0 {
		return stats
	}
	var (
		lots, sold, speed, wins, rounds int
		price, value, appraised         float64
		bidCV, topShare, early          float64
		seats, winners                  float64
		winnerSeats, rankWins, out      int
		hypes, hot, cold, hype          int
		plan, noPlan                    [2]float64 // 盈亏之和, 席位数
	)
	bots := playerCount - sq.humans
	var allValue float64
	for idx := range matches {
		m := &matches[idx]
		hypes, hot, cold, hype = hypes+int(m.hypes), hot+int(m.hot), cold+int(m.cold), hype+int(m.hype)
		var (
			profit  [playerCount]int64
			wonMask uint8
			anySold bool
		)
		for _, l := range m.lots {
			lots++
			rounds += int(l.round)
			bidCV += l.bidCV
			topShare += l.topShare
			appraised += float64(l.appraise)
			allValue += float64(l.value)
			if !l.sold {
				continue
			}
			anySold = true
			sold++
			if l.speed {
				speed++
			}
			paid := settlePrice(rule, l.top, l.second)
			price += float64(paid)
			value += float64(l.value)
			if paid > 0 {
				early += float64(l.early) / float64(paid)
			}
			profit[l.winner-1] += scale(l.value, int64(venue.BasisPoints-sellFee)) - paid
			wonMask |= 1 << (l.winner - 1)
			if int(l.winner) <= sq.humans {
				wins++
			}
		}

		// 模拟中的真人都是正式局, 每人都交了入场费, 全部流拍时退还
		fee := int64(0)
		if anySold {
			fee = rule.EntryFee
		}
		best := 0
		for i := range profit {
			if profit[i] > profit[best] {
				best = i
			}
		}
		for i := range sq.humans {
			result := profit[i] - fee
			seats += float64(result)
			if wonMask&(1<<i) != 0 {
				winners += float64(result)
				winnerSeats++
			}
			if i == best && profit[i] > 0 {
				rankWins++
			}
			if m.carry[i] < rule.StartPrice {
				out++
			}
			if len(m.lots) > 1 {
				if m.planner[i] {
					plan[0], plan[1] = plan[0]+float64(result), plan[1]+1
				} else {
					noPlan[0], noPlan[1] = noPlan[0]+float64(result), noPlan[1]+1
				}
			}
		}
	}

	bp := func(x float64) int32 { return int32(math.Round(x * venue.BasisPoints)) }
	stats.Lots = int32(math.Round(float64(lots) * 100 / float64(n)))
	stats.Sold = bp(float64(sold) / float64(lots))
	if value > 0 {
		stats.PriceValue = bp(price / value)
	}
	stats.SpeedWin = bp(float64(speed) / float64(lots))
	stats.BidCV = bp(bidCV / float64(lots))
	stats.TopShare = bp(topShare / float64(lots))
	if bots > 0 && allValue > 0 {
		stats.AppraiseBias = bp(appraised / (allValue * float64(bots)))
	}
	stats.AvgRounds = int32(math.Round(float64(rounds) * 100 / float64(lots)))
	if sold > 0 {
		stats.EarlyShare = bp(early / float64(sold))
	}
	if sq.humans > 0 {
		perSeat := float64(n * sq.humans)
		stats.WinRate = bp(float64(wins) / float64(lots*sq.humans))
		stats.SeatEV = int64(math.Round(seats / perSeat))
		if winnerSeats > 0 {
			stats.WinnerEV = int64(math.Round(winners / float64(winnerSeats)))
		}
		stats.RankWin = bp(float64(rankWins) / perSeat)
		stats.BudgetOut = bp(float64(out) / perSeat)
		if plan[1] > 0 && noPlan[1] > 0 {
			stats.PlanGain = int64(math.Round(plan[0]/plan[1] - noPlan[0]/noPlan[1]))
		}
	}
	if hypes > 0 {
		stats.HypeHot, stats.HypeCold = bp(float64(hot)/float64(hypes)), bp(float64(cold)/float64(hypes))
	}
	stats.HypeEnd = int32(math.Round(float64(hype) / float64(n)))
	return stats
}

// solveEntryFee 入场费: 让 sq 每个真人席位每局的平均盈亏等于 seatEV, 不低于 0; 成交价按 rule 的领先折让
//
// 入场费不影响出价, 只平移盈亏; 全部流拍时退还, 至少成交一个拍品的仓库才收, 所以按这种仓库的比例放大。不收入场费时盈亏已经不高于目标的为 0。
func solveEntryFee(sq *squad, matches []matchSim, rule venue.AuctionRule, sellFee int32, seatEV int64) int64 {
	rule.EntryFee = 0
	stats := sq.summarize(matches, &rule, sellFee)
	var charged int64
	for i := range matches {
		if matches[i].sold() {
			charged++
		}
	}
	if charged == 0 {
		return 0
	}
	return max((stats.SeatEV-seatEV)*int64(len(matches))/charged, 0)
}

// solveDiscount 领先折让: 在 [0, maxDiscount] 中按 discountStep 取值, 取全部拍品的成交价 ÷ 货仓价值最接近 target 的, 一样近时取小的
//
// 折让越大成交价越低; 不打折时已经不高于目标的为 0, 打到上限仍高于目标的为上限, 由闸门判定是否可用。
func solveDiscount(matches []matchSim, rule venue.AuctionRule, target, maxDiscount int32) int32 {
	best, gap := int32(0), math.Inf(1)
	for d := int32(0); d <= maxDiscount; d += discountStep {
		rule.LeadDiscount = d
		var price, value float64
		for i := range matches {
			for _, l := range matches[i].lots {
				if l.sold {
					price += float64(settlePrice(&rule, l.top, l.second))
					value += float64(l.value)
				}
			}
		}
		if value == 0 {
			return 0
		}
		if g := math.Abs(price/value*venue.BasisPoints - float64(target)); g < gap {
			best, gap = d, g
		}
	}
	return best
}

// variation 总体变异系数, 标准差 ÷ 平均值; 不到两个数时为 0
func variation(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	var squares float64
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	return math.Sqrt(squares/float64(len(values))) / mean
}
