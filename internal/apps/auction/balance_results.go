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

// summarize 按 rule 的领先折让和入场费统计一种阵容的结果, 藏品按扣掉出售手续费后的回收价计
//
// 成交、价格、速胜、离散度、估值和胜率按拍品统计, 盈亏按仓库统计; 仓库盈亏按 rule 的折让重算, 与模拟时的折让不同时剩余资金不重算。
func (sq *squad) summarize(matches []matchSim, rule *venue.AuctionRule, sellFee int32) venue.SquadStats {
	stats := venue.SquadStats{Squad: sq.code, Humans: int32(sq.humans)}
	n := len(matches)
	if n == 0 {
		return stats
	}
	var (
		lots, sold, speed, wins, rounds int
		price, value, appraised         float64
		bidCV, topShare, early          float64
		seats, winners                  float64
		winnerSeats, rankWins, out      int
		hypes, hot, cold, hype          int
		plan, noPlan                    [2]float64 // 盈亏之和, 席位数
	)
	bots := playerCount - sq.humans
	var allValue float64
	for idx := range matches {
		m := &matches[idx]
		hypes, hot, cold, hype = hypes+int(m.hypes), hot+int(m.hot), cold+int(m.cold), hype+int(m.hype)
		var (
			profit  [playerCount]int64
			wonMask uint8
			anySold bool
		)
		for _, l := range m.lots {
			lots++
			rounds += int(l.round)
			bidCV += l.bidCV
			topShare += l.topShare
			appraised += float64(l.appraise)
			allValue += float64(l.value)
			if !l.sold {
				continue
			}
			anySold = true
			sold++
			if l.speed {
				speed++
			}
			paid := settlePrice(rule, l.top, l.second)
			price += float64(paid)
			value += float64(l.value)
			if paid > 0 {
				early += float64(l.early) / float64(paid)
			}
			profit[l.winner-1] += scale(l.value, int64(venue.BasisPoints-sellFee)) - paid
			wonMask |= 1 << (l.winner - 1)
			if int(l.winner) <= sq.humans {
				wins++
			}
		}

		// 模拟中的真人都是正式局, 每人都交了入场费, 全部流拍时退还
		fee := int64(0)
		if anySold {
			fee = rule.EntryFee
		}
		best := 0
		for i := range profit {
			if profit[i] > profit[best] {
				best = i
			}
		}
		for i := range sq.humans {
			result := profit[i] - fee
			seats += float64(result)
			if wonMask&(1<<i) != 0 {
				winners += float64(result)
				winnerSeats++
			}
			if i == best && profit[i] > 0 {
				rankWins++
			}
			if m.carry[i] < rule.StartPrice {
				out++
			}
			if len(m.lots) > 1 {
				if m.planner[i] {
					plan[0], plan[1] = plan[0]+float64(result), plan[1]+1
				} else {
					noPlan[0], noPlan[1] = noPlan[0]+float64(result), noPlan[1]+1
				}
			}
		}
	}

	bp := func(x float64) int32 { return int32(math.Round(x * venue.BasisPoints)) }
	stats.Lots = int32(math.Round(float64(lots) * 100 / float64(n)))
	stats.Sold = bp(float64(sold) / float64(lots))
	if value > 0 {
		stats.PriceValue = bp(price / value)
	}
	stats.SpeedWin = bp(float64(speed) / float64(lots))
	stats.BidCV = bp(bidCV / float64(lots))
	stats.TopShare = bp(topShare / float64(lots))
	if bots > 0 && allValue > 0 {
		stats.AppraiseBias = bp(appraised / (allValue * float64(bots)))
	}
	stats.AvgRounds = int32(math.Round(float64(rounds) * 100 / float64(lots)))
	if sold > 0 {
		stats.EarlyShare = bp(early / float64(sold))
	}
	if sq.humans > 0 {
		perSeat := float64(n * sq.humans)
		stats.WinRate = bp(float64(wins) / float64(lots*sq.humans))
		stats.SeatEV = int64(math.Round(seats / perSeat))
		if winnerSeats > 0 {
			stats.WinnerEV = int64(math.Round(winners / float64(winnerSeats)))
		}
		stats.RankWin = bp(float64(rankWins) / perSeat)
		stats.BudgetOut = bp(float64(out) / perSeat)
		if plan[1] > 0 && noPlan[1] > 0 {
			stats.PlanGain = int64(math.Round(plan[0]/plan[1] - noPlan[0]/noPlan[1]))
		}
	}
	if hypes > 0 {
		stats.HypeHot, stats.HypeCold = bp(float64(hot)/float64(hypes)), bp(float64(cold)/float64(hypes))
	}
	stats.HypeEnd = int32(math.Round(float64(hype) / float64(n)))
	return stats
}

// solveEntryFee 入场费: 让 sq 每个真人席位每局的平均盈亏等于 seatEV, 不低于 0; 成交价按 rule 的领先折让
//
// 入场费不影响出价, 只平移盈亏; 全部流拍时退还, 至少成交一个拍品的仓库才收, 所以按这种仓库的比例放大。不收入场费时盈亏已经不高于目标的为 0。
func solveEntryFee(sq *squad, matches []matchSim, rule venue.AuctionRule, sellFee int32, seatEV int64) int64 {
	rule.EntryFee = 0
	stats := sq.summarize(matches, &rule, sellFee)
	var charged int64
	for i := range matches {
		if matches[i].sold() {
			charged++
		}
	}
	if charged == 0 {
		return 0
	}
	return max((stats.SeatEV-seatEV)*int64(len(matches))/charged, 0)
}

// solveDiscount 领先折让: 在 [0, maxDiscount] 中按 discountStep 取值, 取全部拍品的成交价 ÷ 货仓价值最接近 target 的, 一样近时取小的
//
// 折让越大成交价越低; 不打折时已经不高于目标的为 0, 打到上限仍高于目标的为上限, 由闸门判定是否可用。
func solveDiscount(matches []matchSim, rule venue.AuctionRule, target, maxDiscount int32) int32 {
	best, gap := int32(0), math.Inf(1)
	for d := int32(0); d <= maxDiscount; d += discountStep {
		rule.LeadDiscount = d
		var price, value float64
		for i := range matches {
			for _, l := range matches[i].lots {
				if l.sold {
					price += float64(settlePrice(&rule, l.top, l.second))
					value += float64(l.value)
				}
			}
		}
		if value == 0 {
			return 0
		}
		if g := math.Abs(price/value*venue.BasisPoints - float64(target)); g < gap {
			best, gap = d, g
		}
	}
	return best
}

// variation 总体变异系数, 标准差 ÷ 平均值; 不到两个数时为 0
func variation(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	var squares float64
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	return math.Sqrt(squares/float64(len(values))) / mean
}
