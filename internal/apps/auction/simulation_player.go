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
	"math/rand/v2"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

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
