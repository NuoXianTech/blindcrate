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
