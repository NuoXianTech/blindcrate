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
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"gorm.io/gorm"
)

// weightedPicker 预计算前缀和的权重抽取器, 与 loot.PickIndexWith 消耗相同的随机数并得到相同下标
type weightedPicker struct {
	prefix []int64
	total  int64
}

// newWeightedPicker 构建权重抽取器, 权重需全部大于 0 且之和不溢出, 与 loot.PickIndexWith 一致
func newWeightedPicker(weights []int64) weightedPicker {
	prefix := make([]int64, len(weights))
	var total int64
	for i, weight := range weights {
		if weight <= 0 || total > math.MaxInt64-weight {
			panic(fmt.Sprintf("venue: invalid weights %v", weights))
		}
		total += weight
		prefix[i] = total
	}
	if total == 0 {
		panic("venue: empty weights")
	}
	return weightedPicker{prefix: prefix, total: total}
}

func (p *weightedPicker) pick(randN func(n int64) int64) int {
	return p.search(randN(p.total))
}

func (p *weightedPicker) pickRand(rng *rand.Rand) int {
	return p.search(rng.Int64N(p.total))
}

func (p *weightedPicker) search(n int64) int {
	prefix := p.prefix
	if len(prefix) <= 8 {
		for i, v := range prefix {
			if n < v {
				return i
			}
		}
		panic("venue: unreachable")
	}
	lo, hi := 0, len(prefix)-1
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if n < prefix[mid] {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// slotPool 一个档位的掉落池, 生成时在内存中抽取
type slotPool struct {
	slot    Slot
	entries []loot.EntryDetail
	weights []int64
}

// entryPlan 预展开的掉落条目, 避免生成货仓时反复查物品表和比较货币
type entryPlan struct {
	piece        Piece
	area         int64
	countsValue  bool // 回收货币与出价货币一致, 计入货仓价值
	minQuantity  int64
	quantitySpan int64
}

// slotPlan 预展开的档位及其权重抽取器
type slotPlan struct {
	chance    int64
	minTimes  int64
	timesSpan int64
	entries   []entryPlan
	picker    weightedPicker
}

// depotPlan 只读的预编译货仓规则, 可被多个 goroutine 安全共享
type depotPlan struct {
	grid         Grid
	area         int64
	maxRerolls   int32
	slots        []slotPlan
	swingFactors []int64
	swingPicker  weightedPicker
}

// pieceSize 仅统计摆放和价值时使用的精简尺寸结构
type pieceSize struct {
	width  int16
	height int16
}

// Generator 按地图的货仓规则生成货仓; 掉落池和物品在创建时读取, 之后生成不再查库
//
// 不是并发安全的, 每次开局或模拟各自创建。
type Generator struct {
	rule     DepotRule
	currency string
	slots    []slotPool
	items    map[uint64]*item.Item
	randN    func(n int64) int64 // 返回 [0, n) 内的随机数
	plan     *depotPlan
}

// NewGenerator 读取货仓规则引用的掉落池和物品, 使用 crypto/rand 播种的 ChaCha8 CSPRNG 抽取
//
// 掉落池不存在、已停用、没有可抽取的条目, 有货币条目或不是藏品的物品时返回 *InvalidError。
func NewGenerator(tx *gorm.DB, rule DepotRule, bidCurrency string) (*Generator, error) {
	gens, _, err := newGenerators(tx, []DepotRule{rule}, bidCurrency, loot.NewCryptoRand().Int64N)
	if err != nil {
		return nil, err
	}
	return gens[0], nil
}

// newGenerators 批量加载多套货仓规则引用的掉落池和物品: 相同掉落池代码去重只查一次, 全部物品合并做一次 item.Resolve
func newGenerators(tx *gorm.DB, rules []DepotRule, bidCurrency string, randN func(int64) int64) ([]*Generator, map[uint64]*item.Item, error) {
	type cachedPool struct {
		entries []loot.EntryDetail
		weights []int64
	}
	poolCache := make(map[string]cachedPool)
	gens := make([]*Generator, len(rules))
	itemSet := make(map[uint64]struct{})
	var itemIDs []uint64

	for r, rule := range rules {
		g := &Generator{rule: rule, currency: bidCurrency, slots: make([]slotPool, len(rule.Slots)), randN: randN}
		for i, slot := range rule.Slots {
			cp, ok := poolCache[slot.Pool]
			if !ok {
				_, entries, err := loot.QueryAvailable(tx, slot.Pool)
				if err != nil {
					switch err.Error() {
					case loot.PoolNotFound, loot.PoolDisabled, loot.PoolEmpty:
						return nil, nil, invalid(SlotPoolInvalid, i+1, err.Error())
					}
					return nil, nil, err
				}
				weights := make([]int64, len(entries))
				for j, entry := range entries {
					if entry.ItemID == 0 {
						return nil, nil, invalid(SlotPoolInvalid, i+1, SlotPoolHasMoney)
					}
					weights[j] = int64(entry.Weight)
					if _, seen := itemSet[entry.ItemID]; !seen {
						itemSet[entry.ItemID] = struct{}{}
						itemIDs = append(itemIDs, entry.ItemID)
					}
				}
				cp = cachedPool{entries: entries, weights: weights}
				poolCache[slot.Pool] = cp
			}
			g.slots[i] = slotPool{slot: slot, entries: cp.entries, weights: cp.weights}
		}
		gens[r] = g
	}

	items, err := item.Resolve(tx, itemIDs)
	if err != nil {
		return nil, nil, err
	}

	// 货仓只抽藏品, 道具等其他类别只能通过奖励和商城获得
	for _, g := range gens {
		for i, sp := range g.slots {
			for _, entry := range sp.entries {
				if target := items[entry.ItemID]; target.Category != item.CategoryCollectible {
					return nil, nil, invalid(SlotNotCollectible, i+1, target.Name)
				}
			}
		}
		g.items = items
		g.plan = g.compile()
	}
	return gens, items, nil
}

// Item 返回生成器已预加载的物品元数据, 供开局组装拍品时复用, 避免重复调用 item.Resolve
func (g *Generator) Item(id uint64) *item.Item {
	return g.items[id]
}

// compile 把当前规则、档位和物品预编译成只读计划, 不修改 g
func (g *Generator) compile() *depotPlan {
	p := &depotPlan{
		grid:       g.rule.Grid,
		area:       int64(g.rule.Grid.Width) * int64(g.rule.Grid.Height),
		maxRerolls: g.rule.MaxRerolls,
		slots:      make([]slotPlan, len(g.slots)),
	}
	for i, sp := range g.slots {
		entries := make([]entryPlan, len(sp.entries))
		for j, entry := range sp.entries {
			target := g.items[entry.ItemID]
			entries[j] = entryPlan{
				piece: Piece{
					ItemID:       target.ID,
					Quality:      target.Quality,
					Width:        target.Width,
					Height:       target.Height,
					SellCurrency: target.SellCurrency,
					SellPrice:    target.SellPrice,
				},
				area:         int64(target.Width) * int64(target.Height),
				countsValue:  target.SellCurrency == g.currency,
				minQuantity:  entry.MinQuantity,
				quantitySpan: entry.MaxQuantity - entry.MinQuantity + 1,
			}
		}
		var picker weightedPicker
		if len(sp.weights) > 0 {
			picker = newWeightedPicker(sp.weights)
		}
		p.slots[i] = slotPlan{
			chance:    int64(sp.slot.Chance),
			minTimes:  int64(sp.slot.Min),
			timesSpan: int64(sp.slot.Max-sp.slot.Min) + 1,
			entries:   entries,
			picker:    picker,
		}
	}
	if len(g.rule.Swings) > 0 {
		weights := make([]int64, len(g.rule.Swings))
		factors := make([]int64, len(g.rule.Swings))
		for i, s := range g.rule.Swings {
			weights[i] = int64(s.Weight)
			factors[i] = int64(s.Factor)
		}
		p.swingFactors = factors
		p.swingPicker = newWeightedPicker(weights)
	}
	return p
}

// currentPlan 返回与当前配置一致的只读执行计划
func (g *Generator) currentPlan() *depotPlan {
	if g.plan != nil && len(g.plan.swingFactors) == len(g.rule.Swings) {
		return g.plan
	}
	return g.compile()
}

// Generate 抽取藏品并摆进格子, 摆不下时整仓重抽, 超过重抽次数上限时返回 DepotNotFit
//
// valueFactor 为基点, 按它缩放各档位的抽取次数, 小数部分按概率进位; 10000 表示不缩放。
// 配置了数量波动时先抽一档, 再乘上它的系数, 重抽时不换档。
func (g *Generator) Generate(valueFactor int32) (*Depot, error) {
	return g.currentPlan().generate(g.randN, valueFactor)
}

// generate 按预编译规则生成并摆放一个完整货仓
func (p *depotPlan) generate(randN func(n int64) int64, valueFactor int32) (*Depot, error) {
	swingFactor := int64(BasisPoints)
	if len(p.swingFactors) > 0 {
		swingFactor = p.swingFactors[p.swingPicker.pick(randN)]
	}
	factor := int32(int64(valueFactor) * swingFactor / BasisPoints)
	buf := make([]Piece, 0, 16)
	for range p.maxRerolls + 1 {
		var (
			value int64
			ok    bool
		)
		buf, value, ok = p.draw(buf[:0], randN, factor)
		if !ok {
			continue
		}
		if place(p.grid, buf, randN) {
			return &Depot{Pieces: buf, Value: value}, nil
		}
	}
	return nil, fault.Invalid(DepotNotFit)
}

// draw 按各档位抽取藏品并累加回收价值, 面积超出格子或件数为 0 时返回 false
func (p *depotPlan) draw(buf []Piece, randN func(n int64) int64, valueFactor int32) ([]Piece, int64, bool) {
	var (
		occupied int64
		value    int64
	)
	for i := range p.slots {
		sp := &p.slots[i]
		if randN(BasisPoints) >= sp.chance {
			continue
		}
		times := sp.minTimes + randN(sp.timesSpan)
		scaled := times * int64(valueFactor)
		times = scaled / BasisPoints
		if randN(BasisPoints) < scaled%BasisPoints {
			times++
		}
		for range times {
			e := &sp.entries[sp.picker.pick(randN)]
			quantity := e.minQuantity + randN(e.quantitySpan)
			for range quantity {
				buf = append(buf, e.piece)
				if e.countsValue {
					value += e.piece.SellPrice
				}

				// 面积已经超出格子时一定摆不下, 不用再抽
				if occupied += e.area; occupied > p.area {
					return buf, 0, false
				}
			}
		}
	}
	return buf, value, len(buf) > 0
}

// sample 模拟生成一个货仓并返回总价值、件数和是否摆下, 全程在栈上完成, 零堆分配
func (p *depotPlan) sample(rng *rand.Rand, valueFactor int32) (int64, int, bool) {
	swingFactor := int64(BasisPoints)
	if len(p.swingFactors) > 0 {
		swingFactor = p.swingFactors[p.swingPicker.pickRand(rng)]
	}
	factor := int32(int64(valueFactor) * swingFactor / BasisPoints)
	var sizeBuf [256]pieceSize
	var sizes []pieceSize
	if p.area <= int64(len(sizeBuf)) {
		sizes = sizeBuf[:0]
	}
	for range p.maxRerolls + 1 {
		var (
			occupied int64
			value    int64
			overflow bool
		)
		sizes = sizes[:0]
		for i := range p.slots {
			sp := &p.slots[i]
			if rng.Int64N(BasisPoints) >= sp.chance {
				continue
			}
			times := sp.minTimes + rng.Int64N(sp.timesSpan)
			scaled := times * int64(factor)
			times = scaled / BasisPoints
			if rng.Int64N(BasisPoints) < scaled%BasisPoints {
				times++
			}
			for range times {
				e := &sp.entries[sp.picker.pickRand(rng)]
				quantity := e.minQuantity + rng.Int64N(e.quantitySpan)
				for range quantity {
					if occupied += e.area; occupied > p.area {
						overflow = true
						break
					}
					sizes = append(sizes, pieceSize{width: e.piece.Width, height: e.piece.Height})
					if e.countsValue {
						value += e.piece.SellPrice
					}
				}
				if overflow {
					break
				}
			}
			if overflow {
				break
			}
		}
		if overflow || len(sizes) == 0 {
			continue
		}
		if placeSizes(p.grid, sizes, rng) {
			return value, len(sizes), true
		}
	}
	return 0, 0, false
}

// meanSwing 数量波动的平均系数, 基点; 没有配置时为 BasisPoints
func (g *Generator) meanSwing() float64 {
	var total, weighted float64
	for _, s := range g.rule.Swings {
		total += float64(s.Weight)
		weighted += float64(s.Weight) * float64(s.Factor)
	}
	if total == 0 {
		return BasisPoints
	}
	return weighted / total
}

// withRand 换用 randN 抽取的副本, 不影响 g
func (g *Generator) withRand(randN func(n int64) int64) *Generator {
	clone := *g
	clone.randN = randN
	clone.plan = g.currentPlan()
	return &clone
}

// Seeded 换用以 seed 为种子的 math/rand 抽取的副本, 用于模拟: 生成快, 相同的种子生成相同的货仓; 不影响 g
func (g *Generator) Seeded(seed uint64) *Generator {
	rng := rand.New(rand.NewPCG(seed, seed^simulationSalt))
	clone := *g
	clone.randN = rng.Int64N
	clone.plan = g.currentPlan()
	return &clone
}

// PieceOdds 按公示概率算出每种藏品在一个货仓中的期望件数和平均回收价, 品质和尺寸相同的合在一起, 按品质、宽、高排列
//
// 只用玩家在地图详情中能看到的档位和掉落池概率, 以及物品的品质、尺寸和回收价; 不考虑摆不下时的重抽。
// valueFactor 同 Generate, 数量波动按平均系数计算。
func (g *Generator) PieceOdds(valueFactor int32) []PieceOdds {
	type key struct{ quality, width, height int16 }
	type sum struct{ count, value float64 }
	sums := map[key]*sum{}
	for _, sp := range g.slots {
		var total int64
		for _, weight := range sp.weights {
			total += weight
		}
		times := float64(sp.slot.Chance) / BasisPoints * float64(sp.slot.Min+sp.slot.Max) / 2 * float64(valueFactor) / BasisPoints * g.meanSwing() / BasisPoints
		for i, entry := range sp.entries {
			target := g.items[entry.ItemID]
			count := times * float64(sp.weights[i]) / float64(total) * float64(entry.MinQuantity+entry.MaxQuantity) / 2
			if count <= 0 {
				continue
			}
			k := key{target.Quality, target.Width, target.Height}
			s, ok := sums[k]
			if !ok {
				s = &sum{}
				sums[k] = s
			}
			s.count += count
			if target.SellCurrency == g.currency {
				s.value += count * float64(target.SellPrice)
			}
		}
	}
	odds := make([]PieceOdds, 0, len(sums))
	for k, s := range sums {
		odds = append(odds, PieceOdds{Quality: k.quality, Width: k.width, Height: k.height, Count: s.count, Price: s.value / s.count})
	}
	slices.SortFunc(odds, func(a, b PieceOdds) int {
		return cmp.Or(cmp.Compare(a.Quality, b.Quality), cmp.Compare(a.Width, b.Width), cmp.Compare(a.Height, b.Height))
	})
	return odds
}
