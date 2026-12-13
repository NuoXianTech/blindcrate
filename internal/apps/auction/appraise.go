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
	"cmp"
	"math"
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

// 本文件是人机按公开信息对货仓的估值, 见 appraise
//
// 把公示分布看成: 每种藏品(品质和尺寸相同的算一种)的件数相互独立, 服从以期望件数为均值的泊松分布, 每件扫不扫出轮廓与它是什么无关。
// 这样没扫出的各种藏品仍然相互独立, 扫出的每件是哪一种只看同类藏品的期望件数之比; 每条提示按"说对的可能性为信任度, 说错时只差一档"
// 修正这两样, 不用枚举货仓里的组合。实际的货仓不完全是这样: 各档位的抽取次数有上下限, 数量波动让各种藏品一起变多变少;
// 所以件数推断和信任度留给风格去调, 这里只求方向对、平均不偏。

// negligible 按当前的推断, 一条提示出现的可能性(或它数的藏品的期望件数)小于它时当作不可能发生, 不理会这条提示;
// 也挡住浮点误差凑出来的可能性
const negligible = 1e-9

// belief 对一个货仓里有什么的推断
type belief struct {
	kinds       []venue.PieceOdds // 公示分布中期望件数大于 0 的藏品
	levels      []int16           // 可能出现的品质, 从低到高
	hidden      []float64         // 每种藏品还没扫出的期望件数, 同 kinds 的顺序
	prints      []Footprint       // 扫出轮廓的藏品
	shares      []float64         // 扫出轮廓的每件是各种藏品的概率, 每件占 len(kinds) 个, 和为 1; 见 row
	kindsSorted bool              // kinds 已按品质升序排列
}

// sizeClass 估值方式下藏品按尺寸归的类: 按尺寸时为宽和高, 按面积时为面积, 不看尺寸时都是同一类
type sizeClass struct{ width, height int16 }

func classOf(perception string, width, height int16) sizeClass {
	switch perception {
	case PerceptionArea:
		return sizeClass{width * height, 0}
	case PerceptionQuality:
		return sizeClass{}
	}
	return sizeClass{width, height}
}

// classStats 一类藏品按期望件数归一化后的回收价均值与方差
type classStats struct {
	mean     float64
	variance float64
}

// oddsModel 按公示分布预计算的只读估值模型, 供同一地图档次的大量对局模拟并发复用
type oddsModel struct {
	kinds        []venue.PieceOdds // 归一化后的藏品分布: 去重合并并按品质升序排列
	levels       []int16           // 可能出现的品质, 从低到高
	total        float64           // 期望总件数
	meanValue    float64           // 精确期望价值
	hiddenVar    float64           // 泊松未扫出价值的基准方差 sum(Count × Price²)
	expected     int64             // 四舍五入后的期望价值, 同 expectedValue
	countQuality int16             // "件数"提示统计的最低品质, 同 hintCountQuality
	allStats     classStats
	allRow       []float64

	sizeLookup [17][17]int16
	sizeKeys   []sizeClass
	sizeStats  []classStats
	sizeRows   []float64

	areaLookup [257]int16
	areaKeys   []int16
	areaStats  []classStats
	areaRows   []float64
}

// normalizeOdds 规范化公示分布: 过滤非正件数, 合并品质、尺寸和回收价完全相同的条目并按品质升序排列
func normalizeOdds(odds []venue.PieceOdds) (kinds []venue.PieceOdds, levels []int16, total, meanValue, hiddenVar float64) {
	for _, o := range odds {
		if o.Count <= 0 {
			continue
		}
		total += o.Count
		meanValue += o.Count * o.Price
		hiddenVar += o.Count * o.Price * o.Price
		merged := false
		for i := range kinds {
			k := &kinds[i]
			if k.Quality == o.Quality && k.Width == o.Width && k.Height == o.Height && k.Price == o.Price {
				k.Count += o.Count
				merged = true
				break
			}
		}
		if !merged {
			kinds = append(kinds, o)
			levels = append(levels, o.Quality)
		}
	}
	if total <= 0 {
		return nil, nil, 0, 0, 0
	}
	slices.SortFunc(kinds, func(a, b venue.PieceOdds) int {
		return cmp.Or(cmp.Compare(a.Quality, b.Quality), cmp.Compare(a.Width, b.Width), cmp.Compare(a.Height, b.Height), cmp.Compare(a.Price, b.Price))
	})
	slices.Sort(levels)
	levels = slices.Compact(levels)
	return kinds, levels, total, meanValue, hiddenVar
}

// normalizeRow 将非负权重行归一化为和为 1 的概率分布, 并返回对应的回收价均值与方差
func normalizeRow(row []float64, kinds []venue.PieceOdds, sum float64) classStats {
	var mean, second float64
	for i, k := range kinds {
		if row[i] > 0 {
			share := row[i] / sum
			row[i] = share
			mean += share * k.Price
			second += share * k.Price * k.Price
		}
	}
	return classStats{mean: mean, variance: second - mean*mean}
}

// hiddenScale 计算未扫出藏品期望件数的缩放系数(含件数推断)
func hiddenScale(hidden, inference float64, prints int, total float64) float64 {
	scale := hidden
	if seen := 1 - hidden; inference > 0 && seen > 0 {
		scale *= 1 - inference + inference*float64(prints)/(total*seen)
	}
	return scale
}

// newOddsModel 按公示分布预计算各尺寸类和面积类的归一化概率行、均值和方差; 公示分布为空时返回 nil
//
// 先通过 normalizeOdds 合并品质、尺寸和回收价完全相同的条目并按品质升序排列, 期望和方差与原分布严格等价。
func newOddsModel(odds []venue.PieceOdds) *oddsModel {
	kinds, levels, total, meanValue, hiddenVar := normalizeOdds(odds)
	if total <= 0 {
		return nil
	}
	m := &oddsModel{
		kinds:        kinds,
		levels:       levels,
		total:        total,
		meanValue:    meanValue,
		hiddenVar:    hiddenVar,
		expected:     int64(math.Round(meanValue)),
		countQuality: hintCountQuality(kinds),
	}

	kindCount := len(kinds)
	m.allRow = make([]float64, kindCount)
	for i, k := range kinds {
		m.allRow[i] = k.Count
	}
	m.allStats = normalizeRow(m.allRow, kinds, total)

	for w := range m.sizeLookup {
		for h := range m.sizeLookup[w] {
			m.sizeLookup[w][h] = -1
		}
	}
	for a := range m.areaLookup {
		m.areaLookup[a] = -1
	}

	// 按尺寸(宽、高)预计算每一类的归一化概率行和均值、方差
	for _, k := range kinds {
		sc := sizeClass{k.Width, k.Height}
		if slices.Contains(m.sizeKeys, sc) {
			continue
		}
		idx := len(m.sizeKeys)
		m.sizeKeys = append(m.sizeKeys, sc)
		if sc.width >= 0 && sc.width <= 16 && sc.height >= 0 && sc.height <= 16 {
			m.sizeLookup[sc.width][sc.height] = int16(idx)
		}
	}
	m.sizeStats = make([]classStats, len(m.sizeKeys))
	m.sizeRows = make([]float64, len(m.sizeKeys)*kindCount)
	for c, sc := range m.sizeKeys {
		row := m.sizeRows[c*kindCount : (c+1)*kindCount]
		var sum float64
		for i, k := range kinds {
			if k.Width == sc.width && k.Height == sc.height {
				row[i] = k.Count
				sum += k.Count
			}
		}
		m.sizeStats[c] = normalizeRow(row, kinds, sum)
	}

	// 按面积预计算每一类的归一化概率行和均值、方差
	for _, k := range kinds {
		area := k.Width * k.Height
		if slices.Contains(m.areaKeys, area) {
			continue
		}
		idx := len(m.areaKeys)
		m.areaKeys = append(m.areaKeys, area)
		if area >= 0 && int(area) < len(m.areaLookup) {
			m.areaLookup[area] = int16(idx)
		}
	}
	m.areaStats = make([]classStats, len(m.areaKeys))
	m.areaRows = make([]float64, len(m.areaKeys)*kindCount)
	for c, area := range m.areaKeys {
		row := m.areaRows[c*kindCount : (c+1)*kindCount]
		var sum float64
		for i, k := range kinds {
			if k.Width*k.Height == area {
				row[i] = k.Count
				sum += k.Count
			}
		}
		m.areaStats[c] = normalizeRow(row, kinds, sum)
	}

	return m
}

func (m *oddsModel) lookupSize(w, h int16) int {
	if w >= 0 && w <= 16 && h >= 0 && h <= 16 {
		return int(m.sizeLookup[w][h])
	}
	for i, sc := range m.sizeKeys {
		if sc.width == w && sc.height == h {
			return i
		}
	}
	return -1
}

func (m *oddsModel) lookupArea(w, h int16) int {
	area := int(w) * int(h)
	if area >= 0 && area < len(m.areaLookup) {
		return int(m.areaLookup[area])
	}
	for i, a := range m.areaKeys {
		if int(a) == area {
			return i
		}
	}
	return -1
}

func (m *oddsModel) classRow(perception string, w, h int16) []float64 {
	k := len(m.kinds)
	switch perception {
	case PerceptionQuality:
		return m.allRow
	case PerceptionArea:
		if idx := m.lookupArea(w, h); idx >= 0 {
			return m.areaRows[idx*k : (idx+1)*k]
		}
		return m.allRow
	default:
		if idx := m.lookupSize(w, h); idx >= 0 {
			return m.sizeRows[idx*k : (idx+1)*k]
		}
		return m.allRow
	}
}

// priorMean 不看提示(仅按公示分布与已扫出轮廓)的 O(F) 零分配先验估值
func (m *oddsModel) priorMean(footprints []Footprint, scale float64, perception string) float64 {
	mean := m.meanValue * scale
	switch perception {
	case PerceptionQuality:
		mean += float64(len(footprints)) * m.allStats.mean
	case PerceptionArea:
		for i := range footprints {
			if idx := m.lookupArea(footprints[i].Width, footprints[i].Height); idx >= 0 {
				mean += m.areaStats[idx].mean
			} else {
				mean += m.allStats.mean
			}
		}
	default:
		for i := range footprints {
			if idx := m.lookupSize(footprints[i].Width, footprints[i].Height); idx >= 0 {
				mean += m.sizeStats[idx].mean
			} else {
				mean += m.allStats.mean
			}
		}
	}
	return mean
}

// priorValue 仅有价值高低提示时的 O(F) 零分配先验期望与方差计算
func (m *oddsModel) priorValue(footprints []Footprint, scale float64, perception string) (mean, variance float64) {
	mean = m.meanValue * scale
	variance = m.hiddenVar * scale
	switch perception {
	case PerceptionQuality:
		n := float64(len(footprints))
		mean += n * m.allStats.mean
		variance += n * m.allStats.variance
	case PerceptionArea:
		for i := range footprints {
			st := m.allStats
			if idx := m.lookupArea(footprints[i].Width, footprints[i].Height); idx >= 0 {
				st = m.areaStats[idx]
			}
			mean += st.mean
			variance += st.variance
		}
	default:
		for i := range footprints {
			st := m.allStats
			if idx := m.lookupSize(footprints[i].Width, footprints[i].Height); idx >= 0 {
				st = m.sizeStats[idx]
			}
			mean += st.mean
			variance += st.variance
		}
	}
	return mean, max(variance, 0)
}

// newBelief 只看公示分布和轮廓的推断, 公示分布为空时返回 nil
//
// 没扫出的每种藏品按期望件数 × hidden(每件到这一轮还没扫出的概率, 见 hiddenShare)计。inference 为件数推断(0-1), 见 basicParams:
// 扫出的件数 ÷ 扫出的概率是对总件数的估计, 按 inference 与期望件数加权; 平均下来仍是期望件数, 不会让估值整体偏高或偏低。
// 扫出的每件按估值方式归类, 是同类中各种藏品的概率与期望件数成正比; 不看尺寸或公示分布中没有同类时按全部藏品算。
func newBelief(odds []venue.PieceOdds, footprints []Footprint, hidden float64, perception string, inference float64) *belief {
	b := &belief{}
	if !b.initFromOdds(odds, footprints, hidden, perception, inference, nil, nil, nil, nil) {
		return nil
	}
	return b
}

// initFromOdds 把公示分布和轮廓填充到 b, 传入栈缓冲区时避免堆分配
func (b *belief) initFromOdds(
	odds []venue.PieceOdds, footprints []Footprint, hidden float64, perception string, inference float64,
	kindsBuf []venue.PieceOdds, levelsBuf []int16, hiddenBuf []float64, sharesBuf []float64,
) bool {
	b.prints = footprints
	b.kinds = kindsBuf[:0]
	b.levels = levelsBuf[:0]
	b.kindsSorted = true
	var total float64
	for _, o := range odds {
		if o.Count > 0 {
			if len(b.kinds) > 0 && o.Quality < b.kinds[len(b.kinds)-1].Quality {
				b.kindsSorted = false
			}
			b.kinds = append(b.kinds, o)
			b.levels = append(b.levels, o.Quality)
			total += o.Count
		}
	}
	if total <= 0 {
		return false
	}
	slices.Sort(b.levels)
	b.levels = slices.Compact(b.levels)

	scale := hiddenScale(hidden, inference, len(footprints), total)
	kindCount := len(b.kinds)
	if kindCount <= cap(hiddenBuf) {
		b.hidden = hiddenBuf[:kindCount]
	} else {
		b.hidden = make([]float64, kindCount)
	}
	for i, k := range b.kinds {
		b.hidden[i] = k.Count * scale
	}
	need := len(footprints) * kindCount
	if need <= cap(sharesBuf) {
		b.shares = sharesBuf[:need]
		clear(b.shares)
	} else {
		b.shares = make([]float64, need)
	}
	for f, print := range footprints {
		row, class := b.row(f), classOf(perception, print.Width, print.Height)
		var sum float64
		for i, k := range b.kinds {
			if classOf(perception, k.Width, k.Height) == class {
				row[i] = k.Count
				sum += k.Count
			}
		}
		if sum <= 0 {
			for i, k := range b.kinds {
				row[i] = k.Count
			}
			sum = total
		}
		for i := range row {
			row[i] /= sum
		}
	}
	return true
}

// row 扫出轮廓的第 f 件是各种藏品的概率, 同 kinds 的顺序
func (b *belief) row(f int) []float64 {
	n := len(b.kinds)
	return b.shares[f*n : (f+1)*n]
}

// value 货仓价值的期望和方差: 没扫出的每种藏品的件数按泊松分布, 扫出的每件按它是各种藏品的概率
func (b *belief) value() (mean, variance float64) {
	for i, k := range b.kinds {
		mean += b.hidden[i] * k.Price
		variance += b.hidden[i] * k.Price * k.Price
	}
	for f := range b.prints {
		var m, square float64
		for i, share := range b.row(f) {
			p := b.kinds[i].Price
			m += share * p
			square += share * p * p
		}
		mean += m
		variance += square - m*m
	}
	return mean, max(variance, 0)
}

// nearby 品质 quality 的下一档和上一档, 没有时为 0
func (b *belief) nearby(quality int16) (lower, upper int16) {
	i, found := slices.BinarySearch(b.levels, quality)
	if i > 0 {
		lower = b.levels[i-1]
	}
	if found {
		i++
	}
	if i < len(b.levels) {
		upper = b.levels[i]
	}
	return lower, upper
}

// told 主持人说品质是 said 时, 实际是 actual 的可能性: 说对的可能性为 trust; 说错时只会说成相邻的品质(见 shiftHint),
// 即实际是 said 的下一档 lower 或上一档 upper, 各占一半
func told(actual, said, lower, upper int16, trust float64) float64 {
	switch actual {
	case said:
		return trust
	case lower, upper:
		return (1 - trust) / 2
	}
	return 0
}

// piece 提示: 位置为 (x, y) 的藏品是 quality。只改这一件是各种藏品的概率; 这件既不可能是这个品质, 也不可能被说错成这个品质时不理会
func (b *belief) piece(x, y, quality int16, trust float64) {
	f := -1
	for i := range b.prints {
		if b.prints[i].X == x && b.prints[i].Y == y {
			f = i
			break
		}
	}
	if f < 0 {
		return
	}
	row := b.row(f)
	lower, upper := b.nearby(quality)
	var sum float64
	for i, share := range row {
		sum += share * told(b.kinds[i].Quality, quality, lower, upper, trust)
	}
	if sum < negligible {
		return
	}
	invSum := 1 / sum
	for i := range row {
		row[i] *= told(b.kinds[i].Quality, quality, lower, upper, trust) * invSum
	}
}

// count 提示: 品质不低于 quality 的藏品共有 n 件。把这些藏品的总件数近似成泊松分布, 说对时就是 n 件, 说错时差一件(见 shiftHint),
// 得出总件数的期望并按它调整(见 resize); 返回这个期望, 按当前的推断货仓里不可能有这些藏品时不理会, 返回 false
func (b *belief) count(quality int16, n int32, trust float64) (float64, bool) {
	rate, seen := b.group(quality)
	prior := rate + seen
	if prior < negligible {
		return 0, false
	}

	// 实际有 c 件的可能性正比于 prior^c ÷ c!, 都除以 n 件的: 多一件的是 prior ÷ (n + 1), 少一件的是 n ÷ prior
	exact, more, fewer := trust, (1-trust)/2*prior/float64(n+1), (1-trust)/2*float64(n)/prior
	total := (exact*float64(n) + more*float64(n+1) + fewer*float64(n-1)) / (exact + more + fewer)
	b.resizeGroup(quality, total, rate, seen)
	return total, true
}

// group 品质不低于 quality 的藏品没扫出的和已扫出的期望件数
func (b *belief) group(quality int16) (rate, seen float64) {
	for i, k := range b.kinds {
		if k.Quality >= quality {
			rate += b.hidden[i]
		}
	}
	for f := range b.prints {
		seen += b.atLeast(f, quality)
	}
	return rate, seen
}

// resize 把品质不低于 quality 的藏品的期望件数调整为 total: 扫出的每件是这些藏品的概率按 total 与原来之比修正,
// 其余的件数算在没扫出的里面, 各种藏品之间的比例不变
func (b *belief) resize(quality int16, total float64) {
	rate, seen := b.group(quality)
	b.resizeGroup(quality, total, rate, seen)
}

// resizeGroup 使用已算出的 rate 和 seen 调整期望件数, 避免重复遍历
func (b *belief) resizeGroup(quality int16, total, rate, seen float64) {
	if rate+seen < negligible {
		return
	}
	factor := total / (rate + seen)
	var left float64 // 修正后已扫出的期望件数
	for f := range b.prints {
		// 这件肯定是或肯定不是这些藏品时不用改, 与提示矛盾时(全信"0 件", 却扫出一件只可能是它的)也不改
		share := b.atLeast(f, quality)
		if share < negligible || share > 1-negligible {
			left += share
			continue
		}
		scaled := share * factor / (share*factor + 1 - share)
		upMul := scaled / share
		downMul := (1 - scaled) / (1 - share)
		row := b.row(f)
		for i, k := range b.kinds {
			if k.Quality >= quality {
				row[i] *= upMul
			} else {
				row[i] *= downMul
			}
		}
		left += scaled
	}
	if rate < negligible {
		return
	}
	rest := max(total-left, 0) / rate
	for i, k := range b.kinds {
		if k.Quality >= quality {
			b.hidden[i] *= rest
		}
	}
}

// atLeast 扫出轮廓的第 f 件的品质不低于 quality 的概率
func (b *belief) atLeast(f int, quality int16) float64 {
	var p float64
	for i, share := range b.row(f) {
		if b.kinds[i].Quality >= quality {
			p += share
		}
	}
	return min(p, 1)
}

// below 扫出轮廓的第 f 件的品质不高于 level 的概率
func (b *belief) below(f int, level int16) float64 {
	var p float64
	for i, share := range b.row(f) {
		if b.kinds[i].Quality <= level {
			p += share
		}
	}
	return min(p, 1)
}

// within 货仓里所有藏品的品质都不高于 level 的概率; level 低于所有品质时为货仓是空的概率
func (b *belief) within(level int16) float64 {
	var rate float64
	for i, k := range b.kinds {
		if k.Quality > level {
			rate += b.hidden[i]
		}
	}
	p := math.Exp(-rate)
	for f := range b.prints {
		p *= b.below(f, level)
	}
	return p
}

// best 提示: 货仓里最好的藏品是 quality。"最好的是某一档"等于"都不高于这一档"去掉"都不高于它的下一档";
// 按说对和说错成相邻品质的可能性, 把这几种情况下各种藏品的期望件数和每件的概率加权起来。
// 这之后各种藏品不再相互独立(至少有一件是最好的那一档), 只保留各自的期望, 所以放在指认和件数之后, 见 appraise
func (b *belief) best(quality int16, trust float64) {
	if b.kindsSorted {
		b.bestSorted(quality, trust)
		return
	}

	// scene 最好的品质是 top 的情况: weight 为这时主持人说成 quality 的可能性, all 和 less 为所有藏品都不高于 top、都不高于 top 的下一档 floor 的概率
	type scene struct {
		top, floor        int16
		weight, all, less float64
	}
	lower, upper := b.nearby(quality)
	var scenesBuf [3]scene
	scenes := scenesBuf[:0]
	var total float64
	for _, top := range [...]int16{lower, quality, upper} {
		if !slices.Contains(b.levels, top) {
			continue
		}
		s := scene{top: top, weight: told(top, quality, lower, upper, trust)}
		s.floor, _ = b.nearby(top)
		s.all, s.less = b.within(top), b.within(s.floor)
		total += s.weight * (s.all - s.less)
		scenes = append(scenes, s)
	}
	if total < negligible {
		return
	}
	invTotal := 1 / total

	for i, k := range b.kinds {
		var factor float64
		for _, s := range scenes {
			if k.Quality <= s.top {
				factor += s.weight * s.all
			}
			if k.Quality <= s.floor {
				factor -= s.weight * s.less
			}
		}
		b.hidden[i] *= max(factor, 0) * invTotal
	}
	for f := range b.prints {
		// 除了这一件, 其余的都不高于 top、都不高于 floor 的概率
		var others [3][2]float64
		for j, s := range scenes {
			if p := b.below(f, s.top); p > 0 {
				others[j][0] = s.all / p
			}
			if p := b.below(f, s.floor); p > 0 {
				others[j][1] = s.less / p
			}
		}
		row := b.row(f)
		for i, k := range b.kinds {
			var factor float64
			for j, s := range scenes {
				if k.Quality <= s.top {
					factor += s.weight * others[j][0]
				}
				if k.Quality <= s.floor {
					factor -= s.weight * others[j][1]
				}
			}
			row[i] *= max(factor, 0) * invTotal
		}
	}
}

// bestSorted 针对按品质升序排列的 kinds 优化的 best: 合并重复边界、单遍累加前缀概率并按品质分段乘以常量系数
func (b *belief) bestSorted(quality int16, trust float64) {
	type scene struct {
		top, floor           int16
		weight, all, less    float64
		topBound, floorBound int
	}
	lower, upper := b.nearby(quality)
	var (
		scenesBuf  [3]scene
		scenes     = scenesBuf[:0]
		boundsBuf  [6]int16
		boundCount int
	)
	for _, top := range [...]int16{lower, quality, upper} {
		if !slices.Contains(b.levels, top) {
			continue
		}
		floor, _ := b.nearby(top)
		scenes = append(scenes, scene{top: top, floor: floor, weight: told(top, quality, lower, upper, trust)})
		boundsBuf[boundCount] = floor
		boundCount++
		boundsBuf[boundCount] = top
		boundCount++
	}
	if len(scenes) == 0 {
		return
	}

	// 对最多 6 个品质边界原地排序去重(相邻档次重合后最多 4 个)
	bounds := boundsBuf[:boundCount]
	for i := 1; i < len(bounds); i++ {
		cur := bounds[i]
		j := i - 1
		for j >= 0 && bounds[j] > cur {
			bounds[j+1] = bounds[j]
			j--
		}
		bounds[j+1] = cur
	}
	unique := 1
	for i := 1; i < len(bounds); i++ {
		if bounds[i] != bounds[unique-1] {
			bounds[unique] = bounds[i]
			unique++
		}
	}
	bounds = bounds[:unique]

	// 求出每个边界品质在 kinds 中的右开区间终点 cuts[m], 并从高到低后缀累加未扫出的期望件数
	kindCount := len(b.kinds)
	var cuts [6]int
	k := 0
	for m, bound := range bounds {
		for k < kindCount && b.kinds[k].Quality <= bound {
			k++
		}
		cuts[m] = k
	}
	var hiddenAbove [6]float64
	var suffixHidden float64
	k = kindCount - 1
	for m := len(bounds) - 1; m >= 0; m-- {
		bound := bounds[m]
		for k >= 0 && b.kinds[k].Quality > bound {
			suffixHidden += b.hidden[k]
			k--
		}
		hiddenAbove[m] = suffixHidden
	}

	var withinProb [6]float64
	for m := range bounds {
		withinProb[m] = math.Exp(-hiddenAbove[m])
	}
	var belowCache [32][6]float64
	useCache := len(b.prints) <= len(belowCache)
	for f := range b.prints {
		row := b.row(f)
		var sum float64
		r := 0
		for m := range bounds {
			end := cuts[m]
			for r < end {
				sum += row[r]
				r++
			}
			p := min(sum, 1)
			withinProb[m] *= p
			if useCache {
				belowCache[f][m] = p
			}
		}
	}

	var total float64
	for j := range scenes {
		s := &scenes[j]
		for m, bound := range bounds {
			if bound == s.top {
				s.topBound = m
				s.all = withinProb[m]
			}
			if bound == s.floor {
				s.floorBound = m
				s.less = withinProb[m]
			}
		}
		total += s.weight * (s.all - s.less)
	}
	if total < negligible {
		return
	}
	invTotal := 1 / total

	prev := 0
	for m, bound := range bounds {
		end := cuts[m]
		if end > prev {
			var factor float64
			for _, s := range scenes {
				if bound <= s.top {
					factor += s.weight * s.all
				}
				if bound <= s.floor {
					factor -= s.weight * s.less
				}
			}
			mul := max(factor, 0) * invTotal
			for i := prev; i < end; i++ {
				b.hidden[i] *= mul
			}
			prev = end
		}
	}
	for i := prev; i < kindCount; i++ {
		b.hidden[i] = 0
	}

	for f := range b.prints {
		row := b.row(f)
		var belowProb [6]float64
		if useCache {
			belowProb = belowCache[f]
		} else {
			var sum float64
			r := 0
			for m := range bounds {
				end := cuts[m]
				for r < end {
					sum += row[r]
					r++
				}
				belowProb[m] = min(sum, 1)
			}
		}
		var others [3][2]float64
		for j, s := range scenes {
			if p := belowProb[s.topBound]; p > 0 {
				others[j][0] = s.all / p
			}
			if p := belowProb[s.floorBound]; p > 0 {
				others[j][1] = s.less / p
			}
		}
		prev := 0
		for m, bound := range bounds {
			end := cuts[m]
			if end > prev {
				var factor float64
				for j, s := range scenes {
					if bound <= s.top {
						factor += s.weight * others[j][0]
					}
					if bound <= s.floor {
						factor -= s.weight * others[j][1]
					}
				}
				mul := max(factor, 0) * invTotal
				for i := prev; i < end; i++ {
					row[i] *= mul
				}
				prev = end
			}
		}
		for i := prev; i < kindCount; i++ {
			row[i] = 0
		}
	}
}

// lean 提示: 货仓价值高于(above 次)或不高于(below 次)期望价值 expected。把货仓价值近似成期望为 mean、方差为 variance 的对数正态分布,
// 返回修正后的期望; 两种说法一样多或估值没有不确定性时不变
func lean(mean, variance, expected float64, above, below int, trust float64) float64 {
	if above == below || mean <= 0 || variance <= 0 || expected <= 0 {
		return mean
	}
	spread := math.Sqrt(math.Log1p(variance / (mean * mean)))
	if !(spread > 0) || math.IsInf(spread, 1) {
		return mean
	}
	at := (math.Log(mean/expected) - spread*spread/2) / spread

	// 价值高于期望的概率, 以及这种情况在估值中占的份额
	over, share := normal(at), normal(at+spread)

	// 这些提示在价值高于、不高于期望时出现的可能性
	high := math.Pow(trust, float64(above)) * math.Pow(1-trust, float64(below))
	low := math.Pow(trust, float64(below)) * math.Pow(1-trust, float64(above))
	chance := high*over + low*(1-over)
	if chance <= 0 {
		return mean
	}
	return mean * (high*share + low*(1-share)) / chance
}

// normal 标准正态分布不超过 x 的概率
func normal(x float64) float64 {
	return math.Erfc(-x/math.Sqrt2) / 2
}

// hintSummary 一组提示中包含的提示类型和价值高低统计
type hintSummary struct {
	hasPiece bool
	hasCount bool
	hasBest  bool
	above    int
	below    int
}

// scanHints 一次遍历汇总各类型提示的存在情况与价值高低计数
func scanHints(hints []HintView) (s hintSummary) {
	for i := range hints {
		switch hints[i].Kind {
		case HostHintPiece:
			s.hasPiece = true
		case HostHintCount:
			s.hasCount = true
		case HostHintBest:
			s.hasBest = true
		case HostHintValue:
			if hints[i].Above {
				s.above++
			} else {
				s.below++
			}
		}
	}
	return s
}

// applyHints 按既定顺序把主持人提示应用到 b 并返回最终估值
func (b *belief) applyHints(hints []HintView, summary hintSummary, trust, expected float64) float64 {
	type counted struct {
		quality int16
		total   float64
	}
	var countBuf [4]counted
	counts := countBuf[:0]
	if summary.hasPiece {
		for i := range hints {
			if hints[i].Kind == HostHintPiece {
				b.piece(hints[i].X, hints[i].Y, hints[i].Quality, trust)
			}
		}
	}
	if summary.hasCount {
		for i := range hints {
			if hints[i].Kind == HostHintCount {
				if total, ok := b.count(hints[i].Quality, hints[i].Count, trust); ok {
					counts = append(counts, counted{hints[i].Quality, total})
				}
			}
		}
	}
	if summary.hasBest {
		for i := range hints {
			if hints[i].Kind == HostHintBest {
				b.best(hints[i].Quality, trust)
			}
		}
	}
	for _, c := range counts {
		b.resize(c.quality, c.total)
	}
	mean, variance := b.value()
	if summary.above == summary.below {
		return mean
	}
	return lean(mean, variance, expected, summary.above, summary.below, trust)
}

// appraiseWithModel 使用预计算的 oddsModel 估算货仓价值, 无提示或仅价值提示时走 O(F) 零分配先验路径
func appraiseWithModel(model *oddsModel, footprints []Footprint, hints []HintView, hidden float64, p *basicParams) float64 {
	if model == nil {
		return 0
	}
	scale := hiddenScale(hidden, float64(p.CountInference)/venue.BasisPoints, len(footprints), model.total)
	trust := float64(p.HintTrust) / venue.BasisPoints
	if trust <= 0 || len(hints) == 0 {
		return model.priorMean(footprints, scale, p.Perception)
	}

	summary := scanHints(hints)
	if !summary.hasPiece && !summary.hasCount && !summary.hasBest {
		if summary.above == summary.below {
			return model.priorMean(footprints, scale, p.Perception)
		}
		mean, variance := model.priorValue(footprints, scale, p.Perception)
		return lean(mean, variance, float64(model.expected), summary.above, summary.below, trust)
	}

	kindCount := len(model.kinds)
	var (
		hiddenBuf [64]float64
		sharesBuf [512]float64
	)
	b := belief{
		kinds:       model.kinds,
		levels:      model.levels,
		prints:      footprints,
		kindsSorted: true,
	}
	if kindCount <= len(hiddenBuf) {
		b.hidden = hiddenBuf[:kindCount]
	} else {
		b.hidden = make([]float64, kindCount)
	}
	for i, k := range model.kinds {
		b.hidden[i] = k.Count * scale
	}
	need := len(footprints) * kindCount
	if need <= len(sharesBuf) {
		b.shares = sharesBuf[:need]
	} else {
		b.shares = make([]float64, need)
	}
	for f, print := range footprints {
		copy(b.row(f), model.classRow(p.Perception, print.Width, print.Height))
	}
	return b.applyHints(hints, summary, trust, float64(model.expected))
}

// appraise 按公开信息估算货仓价值: 没扫出的按期望价值 × 还没扫出的概率和扫出的件数折算, 扫出轮廓的每件按估值方式归类,
// 取公示概率下同类藏品按期望件数加权的平均回收价(见 newBelief), 再按主持人的提示修正; 信任度为 0 时不看提示
//
// 提示按种类依次修正, 与给出的先后无关(件数、最好的品质和价值高低每个拍品各只说一次, 见 makeHint): 先是指认藏品的, 再是件数,
// 然后是最好的品质——它让"至少有一件"的那一档变多, 件数的提示已经算过这一档有几件, 所以之后把件数调回去, 只留下它对各档之间比例的修正,
// 不然同样的藏品会算两次, 估值偏高; 最后是价值高低, 它只在前面得出的估值上再偏一些, 前面的提示已经说明货仓值钱时几乎不改变估值。
func appraise(odds []venue.PieceOdds, footprints []Footprint, hints []HintView, hidden float64, p *basicParams) float64 {
	var (
		kindsBuf  [32]venue.PieceOdds
		levelsBuf [16]int16
		hiddenBuf [32]float64
		sharesBuf [256]float64
		b         belief
	)
	if !b.initFromOdds(odds, footprints, hidden, p.Perception, float64(p.CountInference)/venue.BasisPoints, kindsBuf[:0], levelsBuf[:0], hiddenBuf[:0], sharesBuf[:0]) {
		return 0
	}
	trust := float64(p.HintTrust) / venue.BasisPoints
	if trust <= 0 || len(hints) == 0 {
		mean, _ := b.value()
		return mean
	}
	return b.applyHints(hints, scanHints(hints), trust, float64(expectedValue(odds)))
}
