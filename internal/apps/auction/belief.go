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
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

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
