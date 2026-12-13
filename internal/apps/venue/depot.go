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
	"math/bits"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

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

// placeAttempts 随机摆放的尝试次数, 都摆不下时改为逐行扫描
const placeAttempts = 8

// sortPiecesByArea 按面积从大到小稳定排序, 货仓件数少时插入排序无切片接口开销
func sortPiecesByArea(pieces []Piece) {
	for i := 1; i < len(pieces); i++ {
		cur := pieces[i]
		curArea := int32(cur.Width) * int32(cur.Height)
		j := i - 1
		for j >= 0 && int32(pieces[j].Width)*int32(pieces[j].Height) < curArea {
			pieces[j+1] = pieces[j]
			j--
		}
		pieces[j+1] = cur
	}
}

// sortSizesByArea 同 sortPiecesByArea, 用于精简尺寸数组
func sortSizesByArea(sizes []pieceSize) {
	for i := 1; i < len(sizes); i++ {
		cur := sizes[i]
		curArea := int32(cur.width) * int32(cur.height)
		j := i - 1
		for j >= 0 && int32(sizes[j].width)*int32(sizes[j].height) < curArea {
			sizes[j+1] = sizes[j]
			j--
		}
		sizes[j+1] = cur
	}
}

// place 按面积从大到小摆放, 每件在所有放得下的位置中随机选一个; 随机摆放 placeAttempts 次都摆不下时改为逐行扫描找第一个放得下的位置,
// 摆放成功率不低于逐行扫描; 全部放下时写入坐标并返回 true
//
// 位置要随机: 逐行扫描时藏品都挤在左上角, 空出的行能透露件数。randN 返回 [0, n) 的随机数。
func place(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	if len(pieces) == 0 {
		return false
	}
	gridArea := int32(grid.Width) * int32(grid.Height)
	var totalArea int32
	for i := range pieces {
		totalArea += int32(pieces[i].Width) * int32(pieces[i].Height)
	}
	if totalArea > gridArea {
		return false
	}
	sortPiecesByArea(pieces)
	for range placeAttempts {
		if arrange(grid, pieces, randN) {
			return true
		}
	}
	return arrange(grid, pieces, nil)
}

// placeSizes 仅验证精简尺寸序列能否摆进格子, 不写入坐标
func placeSizes(grid Grid, sizes []pieceSize, rng *rand.Rand) bool {
	if len(sizes) == 0 {
		return false
	}
	sortSizesByArea(sizes)
	if grid.Width <= 16 && grid.Height <= 16 {
		for range placeAttempts {
			if arrangeSizesBitmask(grid, sizes, rng) {
				return true
			}
		}
		return arrangeSizesBitmask(grid, sizes, nil)
	}
	pieces := make([]Piece, len(sizes))
	for i, s := range sizes {
		pieces[i] = Piece{Width: s.width, Height: s.height}
	}
	randN := rng.Int64N
	for range placeAttempts {
		if arrangeGeneric(grid, pieces, randN) {
			return true
		}
	}
	return arrangeGeneric(grid, pieces, nil)
}

// blockedStarts 把行占用掩码向左展开 width-1 位, 标记宽度为 width 的藏品不能落脚的起始列
func blockedStarts(occupied uint16, width int) uint16 {
	switch width {
	case 1:
		return occupied
	case 2:
		return occupied | (occupied >> 1)
	case 3:
		return occupied | (occupied >> 1) | (occupied >> 2)
	case 4:
		s := occupied | (occupied >> 1)
		return s | (s >> 2)
	default:
		blocked := occupied
		for dx := 1; dx < width; dx++ {
			blocked |= occupied >> dx
		}
		return blocked
	}
}

// bitBoard 用 [16]uint16 位掩码表示 16×16 以内的货仓占用状态, 全程在栈上完成摆放
type bitBoard struct {
	rows  [16]uint16
	spots [256]uint8
}

// findFirst 逐行扫描第一个放得下 w×h 的起始坐标
func (b *bitBoard) findFirst(width, height, w, h int) (int, int, bool) {
	validX := uint16((uint32(1) << (width - w + 1)) - 1)
	maxY := height - h
	for cy := 0; cy <= maxY; cy++ {
		occ := b.rows[cy]
		for dy := 1; dy < h; dy++ {
			occ |= b.rows[cy+dy]
		}
		if avail := ^blockedStarts(occ, w) & validX; avail != 0 {
			return bits.TrailingZeros16(avail), cy, true
		}
	}
	return 0, 0, false
}

// collectSpots 按逐行顺序把所有放得下 w×h 的位置写入 b.spots 并返回候选数量
func (b *bitBoard) collectSpots(width, height, w, h int) int {
	validX := uint16((uint32(1) << (width - w + 1)) - 1)
	maxY := height - h
	n := 0
	for cy := 0; cy <= maxY; cy++ {
		occ := b.rows[cy]
		for dy := 1; dy < h; dy++ {
			occ |= b.rows[cy+dy]
		}
		avail := ^blockedStarts(occ, w) & validX
		base := uint8(cy * width)
		for avail != 0 {
			cx := bits.TrailingZeros16(avail)
			b.spots[n] = base + uint8(cx)
			n++
			avail &= avail - 1
		}
	}
	return n
}

// mark 标记 (x, y) 处的 w×h 区域已占用
func (b *bitBoard) mark(x, y, w, h int) {
	mask := uint16(((uint32(1) << w) - 1) << x)
	for dy := range h {
		b.rows[y+dy] |= mask
	}
}

// arrange 依次摆放每一件: randN 为空时取逐行扫描的第一个放得下的位置, 否则在所有放得下的位置中随机选; 有一件摆不下时返回 false
func arrange(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	if grid.Width <= 16 && grid.Height <= 16 {
		return arrangeBitmask(grid, pieces, randN)
	}
	return arrangeGeneric(grid, pieces, randN)
}

// arrangeBitmask 用 bitBoard 在栈上完成 2D 摆放, 候选位置按逐行顺序收集, 与 arrangeGeneric 行为一致
func arrangeBitmask(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	width, height := int(grid.Width), int(grid.Height)
	var board bitBoard
	for i := range pieces {
		w, h := int(pieces[i].Width), int(pieces[i].Height)
		if w <= 0 || h <= 0 || w > width || h > height {
			return false
		}
		var x, y int
		if randN == nil {
			var ok bool
			if x, y, ok = board.findFirst(width, height, w, h); !ok {
				return false
			}
		} else {
			n := board.collectSpots(width, height, w, h)
			if n == 0 {
				return false
			}
			spot := int(board.spots[randN(int64(n))])
			x, y = spot%width, spot/width
		}
		board.mark(x, y, w, h)
		pieces[i].X, pieces[i].Y = int16(x), int16(y)
	}
	return true
}

// arrangeSizesBitmask 仅验证精简尺寸序列能否按位掩码规则摆下
func arrangeSizesBitmask(grid Grid, sizes []pieceSize, rng *rand.Rand) bool {
	width, height := int(grid.Width), int(grid.Height)
	var board bitBoard
	for i := range sizes {
		w, h := int(sizes[i].width), int(sizes[i].height)
		if w <= 0 || h <= 0 || w > width || h > height {
			return false
		}
		var x, y int
		if rng == nil {
			var ok bool
			if x, y, ok = board.findFirst(width, height, w, h); !ok {
				return false
			}
		} else {
			n := board.collectSpots(width, height, w, h)
			if n == 0 {
				return false
			}
			spot := int(board.spots[rng.Int64N(int64(n))])
			x, y = spot%width, spot/width
		}
		board.mark(x, y, w, h)
	}
	return true
}

// arrangeGeneric 通用摆放实现, 仅在格子超过 16×16 时兜底
func arrangeGeneric(grid Grid, pieces []Piece, randN func(n int64) int64) bool {
	width, height := int(grid.Width), int(grid.Height)
	used := make([]bool, width*height)
	fits := func(x, y, w, h int) bool {
		if x+w > width || y+h > height {
			return false
		}
		for dy := range h {
			for dx := range w {
				if used[(y+dy)*width+x+dx] {
					return false
				}
			}
		}
		return true
	}
	var spots []int // 放得下的位置, y × width + x
	for i := range pieces {
		w, h := int(pieces[i].Width), int(pieces[i].Height)
		spots = spots[:0]
		for y := 0; y < height && (randN != nil || len(spots) == 0); y++ {
			for x := 0; x < width && (randN != nil || len(spots) == 0); x++ {
				if fits(x, y, w, h) {
					spots = append(spots, y*width+x)
				}
			}
		}
		if len(spots) == 0 {
			return false
		}
		spot := spots[0]
		if randN != nil {
			spot = spots[randN(int64(len(spots)))]
		}
		x, y := spot%width, spot/width
		for dy := range h {
			for dx := range w {
				used[(y+dy)*width+x+dx] = true
			}
		}
		pieces[i].X, pieces[i].Y = int16(x), int16(y)
	}
	return true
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

const (
	// simulationSalt 模拟用的随机数的第二个种子
	simulationSalt = 0x9e3779b97f4a7c15

	// simulateShardSize 货仓价值模拟的固定逻辑分片大小, 结果与 CPU 核数无关
	simulateShardSize = 250
)

// shardStats 单个分片的模拟统计
type shardStats struct {
	count    int
	failures int
	pieces   int
	total    int64
}

// lineupPlan 只读的多档次模拟计划
type lineupPlan struct {
	tiers  []*depotPlan
	picker weightedPicker
}

// simulateTask 一项待执行的价值分布模拟任务
type simulateTask struct {
	runs        int
	valueFactor int32
	depot       *depotPlan // 与 lineup 二选一
	lineup      *lineupPlan
	out         *ValueStats
	values      []int64
	shards      []shardStats
}

// Simulate 用固定种子的 math/rand 快速生成 runs 个货仓, 统计摆放失败率和价值分布, 不影响 g 之后的生成
//
// 相同的配置得到相同的结果, 且与运行环境的 CPU 核数无关, 重新保存没改过的地图时推导出的金额不变。
func (g *Generator) Simulate(runs int, valueFactor int32) ValueStats {
	if runs <= 0 {
		return ValueStats{}
	}
	var out ValueStats
	runSimulateTasks([]simulateTask{{
		runs:        runs,
		valueFactor: valueFactor,
		depot:       g.currentPlan(),
		out:         &out,
	}})
	return out
}

// runSimulateTasks 把多个模拟任务按固定分片并行执行, 再按确定性顺序汇总统计
func runSimulateTasks(tasks []simulateTask) {
	type shardWork struct {
		task  int
		shard int
		start int
		count int
	}
	var works []shardWork
	for i := range tasks {
		t := &tasks[i]
		if t.runs <= 0 {
			continue
		}
		numShards := (t.runs + simulateShardSize - 1) / simulateShardSize
		t.values = make([]int64, t.runs)
		t.shards = make([]shardStats, numShards)
		for s := range numShards {
			start := s * simulateShardSize
			end := min(start+simulateShardSize, t.runs)
			works = append(works, shardWork{task: i, shard: s, start: start, count: end - start})
		}
	}
	if len(works) == 0 {
		return
	}

	execShard := func(w shardWork) {
		t := &tasks[w.task]
		seed := uint64(1) + uint64(w.shard)*simulationSalt
		var pcg rand.PCG
		pcg.Seed(seed, (uint64(1)+uint64(w.shard))^simulationSalt)
		rng := rand.New(&pcg)
		dst := t.values[w.start : w.start+w.count]
		var st shardStats
		if t.depot != nil {
			for range w.count {
				val, pieces, ok := t.depot.sample(rng, t.valueFactor)
				if !ok {
					st.failures++
					continue
				}
				dst[st.count] = val
				st.count++
				st.pieces += pieces
				st.total += val
			}
		} else {
			l := t.lineup
			single := len(l.tiers) == 1
			for range w.count {
				tier := 0
				if !single {
					tier = l.picker.pickRand(rng)
				}
				val, pieces, ok := l.tiers[tier].sample(rng, t.valueFactor)
				if !ok {
					st.failures++
					continue
				}
				dst[st.count] = val
				st.count++
				st.pieces += pieces
				st.total += val
			}
		}
		t.shards[w.shard] = st
	}

	workers := min(runtime.GOMAXPROCS(0), len(works))
	if workers <= 1 {
		for _, w := range works {
			execShard(w)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(works) {
						return
					}
					execShard(works[idx])
				}
			}()
		}
		wg.Wait()
	}

	// 每个任务的排序和分位数统计互相独立, 多任务时并行收尾
	finalize := func(t *simulateTask) {
		if t.runs <= 0 {
			return
		}
		var (
			n        int
			failures int
			pieces   int
			total    int64
		)
		for s, st := range t.shards {
			start := s * simulateShardSize
			if st.count > 0 && n != start {
				copy(t.values[n:n+st.count], t.values[start:start+st.count])
			}
			n += st.count
			failures += st.failures
			pieces += st.pieces
			total += st.total
		}
		*t.out = computeValueStats(t.runs, t.values[:n], failures, pieces, total)
	}

	if len(tasks) <= 1 || runtime.GOMAXPROCS(0) <= 1 {
		for i := range tasks {
			finalize(&tasks[i])
		}
		return
	}
	var wg sync.WaitGroup
	wg.Add(len(tasks))
	for i := range tasks {
		go func(t *simulateTask) {
			defer wg.Done()
			finalize(t)
		}(&tasks[i])
	}
	wg.Wait()
}

// computeValueStats 根据全部成功货仓的价值切片计算失败率、分位数和离散度
func computeValueStats(runs int, values []int64, failures, pieces int, total int64) ValueStats {
	stats := ValueStats{FailureRate: int32(failures * BasisPoints / runs)}
	if len(values) == 0 {
		return stats
	}
	slices.Sort(values)
	percentile := func(p int) int64 {
		return values[(len(values)-1)*p/100]
	}
	stats.Mean = total / int64(len(values))
	stats.P10, stats.P50, stats.P90 = percentile(10), percentile(50), percentile(90)
	stats.Max = values[len(values)-1]
	stats.MeanPieces = int32(pieces / len(values))
	if total > 0 {
		mean := float64(total) / float64(len(values))
		var squares float64
		for _, v := range values {
			d := float64(v) - mean
			squares += d * d
		}
		stats.CV = int32(math.Round(math.Sqrt(squares/float64(len(values))) / mean * BasisPoints))
	}
	return stats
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
