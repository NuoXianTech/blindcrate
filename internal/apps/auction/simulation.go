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
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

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
