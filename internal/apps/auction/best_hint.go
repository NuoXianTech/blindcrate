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
)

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
