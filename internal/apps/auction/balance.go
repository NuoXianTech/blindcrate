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
	"math"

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
