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

package venue

import (
	"math/rand/v2"

	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"gorm.io/gorm"
)

// Lineup 按地图的档次生成仓库的拍品: 拍品数在 LotRule 的范围内均匀随机, 每个拍品按权重抽一种档次
//
// 与 Generator 相同, 不是并发安全的。
type Lineup struct {
	min, max int32
	tiers    []*Generator
	weights  []int64
	items    map[uint64]*item.Item
	picker   weightedPicker
	randN    func(n int64) int64
}

// NewLineup 读取各档次引用的掉落池和物品, 使用 crypto/rand 播种的 ChaCha8 CSPRNG 抽取; 错误同 NewGenerator
func NewLineup(tx *gorm.DB, v *Venue) (*Lineup, error) {
	randN := loot.NewCryptoRand().Int64N
	rules := make([]DepotRule, len(v.Lots.Tiers))
	weights := make([]int64, len(v.Lots.Tiers))
	for i, t := range v.Lots.Tiers {
		rules[i] = t.Depot
		weights[i] = int64(t.Weight)
	}
	gens, items, err := newGenerators(tx, rules, v.BidCurrency, randN)
	if err != nil {
		return nil, err
	}
	l := &Lineup{
		min:     v.Lots.Min,
		max:     v.Lots.Max,
		tiers:   gens,
		weights: weights,
		items:   items,
		randN:   randN,
	}
	if len(l.weights) > 0 {
		l.picker = newWeightedPicker(l.weights)
	}
	return l, nil
}

// Item 返回已预加载的物品元数据, 优先查汇总表, 手动构造时回退查各档次生成器
func (l *Lineup) Item(id uint64) *item.Item {
	if l.items != nil {
		return l.items[id]
	}
	for _, g := range l.tiers {
		if target := g.items[id]; target != nil {
			return target
		}
	}
	return nil
}

// compile 把各档次和档次权重预编译成只读模拟计划
func (l *Lineup) compile() *lineupPlan {
	p := &lineupPlan{
		tiers: make([]*depotPlan, len(l.tiers)),
	}
	for i, g := range l.tiers {
		p.tiers[i] = g.currentPlan()
	}
	if len(l.weights) > 0 {
		if l.picker.total > 0 && len(l.picker.prefix) == len(l.weights) {
			p.picker = l.picker
		} else {
			p.picker = newWeightedPicker(l.weights)
		}
	}
	return p
}

// Count 抽一个仓库的拍品数
func (l *Lineup) Count() int {
	if l.min == l.max {
		return int(l.min)
	}
	return int(l.min + int32(l.randN(int64(l.max-l.min+1))))
}

// Pick 按权重抽一种档次, 返回下标, 同 Lots.Tiers 的顺序
func (l *Lineup) Pick() int {
	if len(l.weights) == 1 {
		return 0
	}
	if l.picker.total > 0 && len(l.picker.prefix) == len(l.weights) {
		return l.picker.pick(l.randN)
	}
	return loot.PickIndexWith(l.weights, l.randN)
}

// Tier 第 i 种档次的生成器
func (l *Lineup) Tier(i int) *Generator { return l.tiers[i] }

// Tiers 档次的个数
func (l *Lineup) Tiers() int { return len(l.tiers) }

// Seeded 换用以 seed 为种子的 math/rand 抽取的副本, 各档次的生成器也换用这个随机数; 不影响 l
func (l *Lineup) Seeded(seed uint64) *Lineup {
	rng := rand.New(rand.NewPCG(seed, seed^simulationSalt))
	randN := rng.Int64N
	clone := *l
	clone.randN = randN
	if len(l.weights) > 0 && (l.picker.total == 0 || len(l.picker.prefix) != len(l.weights)) {
		clone.picker = newWeightedPicker(l.weights)
	}
	clone.tiers = make([]*Generator, len(l.tiers))
	for i, g := range l.tiers {
		gc := *g
		gc.randN = randN
		gc.plan = g.currentPlan()
		clone.tiers[i] = &gc
	}
	return &clone
}

// Simulate 模拟 runs 个拍品(按权重混合各档次)的价值分布, 不影响 l 之后的生成
func (l *Lineup) Simulate(runs int, valueFactor int32) ValueStats {
	if runs <= 0 {
		return ValueStats{}
	}
	var out ValueStats
	runSimulateTasks([]simulateTask{{
		runs:        runs,
		valueFactor: valueFactor,
		lineup:      l.compile(),
		out:         &out,
	}})
	return out
}

// SimulateAll 一次并行模拟整体和各档次在排位与人机模式下的价值分布, pveFactor 与排位一致时不重复模拟
//
// 结果与分别调用 l.Simulate 和 l.Tier(i).Simulate 完全一致, 且与运行环境的 CPU 核数无关。
func (l *Lineup) SimulateAll(runs int, pveFactor int32, codes []string) (ranked, pve ValueStats, tiers []TierStats) {
	tiers = make([]TierStats, len(codes))
	for i, code := range codes {
		tiers[i].Code = code
	}
	if runs <= 0 {
		return ranked, pve, tiers
	}
	lp := l.compile()
	samePve := pveFactor == BasisPoints
	multiTier := len(lp.tiers) > 1

	tasks := make([]simulateTask, 0, 2*(1+len(lp.tiers)))
	tasks = append(tasks, simulateTask{runs: runs, valueFactor: BasisPoints, lineup: lp, out: &ranked})
	if !samePve {
		tasks = append(tasks, simulateTask{runs: runs, valueFactor: pveFactor, lineup: lp, out: &pve})
	}
	if multiTier {
		for i := range lp.tiers {
			tasks = append(tasks, simulateTask{runs: runs, valueFactor: BasisPoints, depot: lp.tiers[i], out: &tiers[i].Ranked})
			if !samePve {
				tasks = append(tasks, simulateTask{runs: runs, valueFactor: pveFactor, depot: lp.tiers[i], out: &tiers[i].Pve})
			}
		}
	}
	runSimulateTasks(tasks)

	if samePve {
		pve = ranked
	}
	if !multiTier {
		if len(tiers) == 1 {
			tiers[0].Ranked, tiers[0].Pve = ranked, pve
		}
		return ranked, pve, tiers
	}
	if samePve {
		for i := range tiers {
			tiers[i].Pve = tiers[i].Ranked
		}
	}
	return ranked, pve, tiers
}
