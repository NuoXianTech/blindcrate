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
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

// 本文件是不读写数据库的规则函数, 随机数由调用方传入

// bidder 判定时的一个出价者
type bidder struct {
	Seat  int16
	Bid   int64     // 当前出价, 0 表示没出过价
	BidAt time.Time // 当前出价的提交时间
}

// verdict 一轮的判定结果
type verdict struct {
	Outcome    string  // 为空表示继续下一轮, 否则为 OutcomeSold 或 OutcomeUnsold
	Winner     int16   // 成交者的座位
	Price      int64   // 成交价
	Contenders []int16 // 继续时下一轮可以出价的座位, 为空表示所有人
}

// sortBidders 按出价从高到低, 出价相同时先出价的在前, 再按座位号
func sortBidders(bidders []bidder) []bidder {
	sorted := slices.Clone(bidders)
	sortBiddersInPlace(sorted)
	return sorted
}

// sortBiddersInPlace 原地按出价从高到低排序, 座位数少时插入排序避免闭包和切片克隆开销
func sortBiddersInPlace(bidders []bidder) {
	for i := 1; i < len(bidders); i++ {
		cur := bidders[i]
		j := i - 1
		for j >= 0 && bidderBefore(cur, bidders[j]) {
			bidders[j+1] = bidders[j]
			j--
		}
		bidders[j+1] = cur
	}
}

// bidderBefore a 是否应排在 b 前面: 出价高者在前, 出价相同时先出价者在前, 再按座位号
func bidderBefore(a, b bidder) bool {
	if a.Bid != b.Bid {
		return a.Bid > b.Bid
	}
	if c := a.BidAt.Compare(b.BidAt); c != 0 {
		return c < 0
	}
	return a.Seat < b.Seat
}

// judge 判定第 round 轮, extraRounds 为之前已加的轮数
//
//   - 最后一轮之前: 至少两人出过价, 且第一名不低于第二名 × 本轮速胜倍率、不低于速胜下限时, 第一名成交
//   - 最后一轮及加轮: 没人出过价时流拍; 最高价唯一时成交; 并列时只让并列的人加轮, 加轮用完后先出价的人成交
//
// 成交价见 settlePrice。
func judge(rule *venue.AuctionRule, round, extraRounds int32, bidders []bidder) verdict {
	return judgeSorted(rule, round, extraRounds, sortBidders(bidders))
}

// judgeSorted 对已按 sortBiddersInPlace 排好序的出价者判定本轮结果
func judgeSorted(rule *venue.AuctionRule, round, extraRounds int32, sorted []bidder) verdict {
	var top, second bidder
	if len(sorted) > 0 {
		top = sorted[0]
	}
	if len(sorted) > 1 {
		second = sorted[1]
	}

	if round < rule.Rounds {
		quickWin := int64(rule.QuickWin[round-1])
		if second.Bid > 0 && top.Bid > second.Bid && top.Bid*venue.BasisPoints >= second.Bid*quickWin && top.Bid >= rule.SpeedFloor {
			return verdict{Outcome: OutcomeSold, Winner: top.Seat, Price: settlePrice(rule, top.Bid, second.Bid)}
		}
		return verdict{}
	}

	if top.Bid == 0 {
		return verdict{Outcome: OutcomeUnsold}
	}
	if second.Bid == top.Bid && extraRounds < rule.MaxExtraRounds {
		tied := make([]int16, 0, len(sorted))
		for _, b := range sorted {
			if b.Bid == top.Bid {
				tied = append(tied, b.Seat)
			}
		}
		slices.Sort(tied)
		return verdict{Contenders: tied}
	}
	return verdict{Outcome: OutcomeSold, Winner: top.Seat, Price: settlePrice(rule, top.Bid, second.Bid)}
}

// settlePrice 成交价: 第二名的出价加上第一名领先部分 × (1 - 领先折让); 没有第二名时按起拍价算, 并列时就是最高价
//
// 只按最高价成交时赢家总是买贵, 按第二名的出价成交时赢家白捡; 折让由保存地图时的验算求出, 让成交价平均落在货仓价值 × (1 - 出售手续费率)。
func settlePrice(rule *venue.AuctionRule, top, second int64) int64 {
	base := max(second, rule.StartPrice)
	if top <= base {
		return top
	}
	return base + (top-base)*int64(venue.BasisPoints-rule.LeadDiscount)/venue.BasisPoints
}

// previewPieces 第 1 轮扫出轮廓的藏品, 返回每件是否扫出: 每件按 rate(基点)的概率独立抽取, rate 大于 0 时至少扫出一件
//
// 按概率而不是按比例取整, 否则从扫出的件数就能反推出总件数。randN 返回 [0, n) 的随机数。
func previewPieces(n int, rate int32, randN func(n int64) int64) []bool {
	picked := make([]bool, n)
	if n == 0 || rate <= 0 {
		return picked
	}
	some := false
	for i := range picked {
		if randN(venue.BasisPoints) < int64(rate) {
			picked[i], some = true, true
		}
	}
	if !some {
		picked[randN(int64(n))] = true
	}
	return picked
}

// outlineRounds 每件藏品在拍品的第几轮扫出轮廓, 0 表示不扫出; 开局时一次抽好, 之后每轮只是按轮次公开
//
// 第 1 轮见 previewPieces; 之后每隔 rule.RescanEvery 轮再扫描一次, 直到最后一个加轮, 还没扫出的每件按 rule.RescanRate 的概率扫出,
// 可以一件也扫不出, 否则从"这次没有新轮廓"能推出已经全部扫出。
func outlineRounds(n int, rule *venue.AuctionRule, randN func(n int64) int64) []int32 {
	return outlineRoundsInto(nil, n, rule, randN)
}

// outlineRoundsInto 同 outlineRounds, 复用 dst 切片避免堆分配
func outlineRoundsInto(dst []int32, n int, rule *venue.AuctionRule, randN func(n int64) int64) []int32 {
	if cap(dst) < n {
		dst = make([]int32, n)
	} else {
		dst = dst[:n]
		clear(dst)
	}
	if n > 0 && rule.PreviewRate > 0 {
		some := false
		for i := range dst {
			if randN(venue.BasisPoints) < int64(rule.PreviewRate) {
				dst[i], some = 1, true
			}
		}
		if !some {
			dst[randN(int64(n))] = 1
		}
	}
	for k := int32(1); k <= rule.Rescans(rule.Rounds+rule.MaxExtraRounds); k++ {
		round := 1 + k*rule.RescanEvery
		for i := range dst {
			if dst[i] == 0 && randN(venue.BasisPoints) < int64(rule.RescanRate) {
				dst[i] = round
			}
		}
	}
	return dst
}

// hiddenShare 拍品的第 round 轮每件藏品还没扫出轮廓的概率, 0-1; 忽略第 1 轮至少扫出一件的保底
func hiddenShare(rule *venue.AuctionRule, round int32) float64 {
	share := float64(venue.BasisPoints-rule.PreviewRate) / venue.BasisPoints
	for range rule.Rescans(round) {
		share *= float64(venue.BasisPoints-rule.RescanRate) / venue.BasisPoints
	}
	return share
}

// seatTotal 仓库结算时一个座位的成绩
type seatTotal struct {
	Seat   int16
	Profit int64   // 拿下的拍品的价值 - 成交价之和
	Gap    float64 // 出过价的拍品中 |最后的出价 - 货仓价值| ÷ 货仓价值的平均值, 没出过价时为 -1
}

// rankWarehouse 仓库的名次, 从 1 开始且不重复: 盈亏从高到低; 相同时出过价的在前, 出价离货仓价值越近越前; 再相同时按座位
//
// 一个拍品时与之前的规则一致: 赚钱的成交者第 1, 其他出过价的人按差距排, 之后是没出过价的人, 亏本的成交者最后。
func rankWarehouse(totals []seatTotal) map[int16]int16 {
	order := slices.Clone(totals)
	slices.SortFunc(order, func(a, b seatTotal) int {
		if c := cmp.Compare(b.Profit, a.Profit); c != 0 {
			return c
		}
		if (a.Gap < 0) != (b.Gap < 0) {
			if a.Gap < 0 {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.Gap, b.Gap), cmp.Compare(a.Seat, b.Seat))
	})
	ranks := make(map[int16]int16, len(order))
	for i, t := range order {
		ranks[t.Seat] = int16(i + 1)
	}
	return ranks
}

// botBidAt 人机的出价时间, 只用于并列时比较先后: 在从 start 开始、时长为 length 的一轮内均匀随机, 时间还没到时取 now; length 为 0 时为 now
//
// 真人都提交后本轮提前结束, 不能只在 start 到 now 之间随机, 否则人机总排在最后提交的真人前面。
// 这样真人和人机的时间同分布, 真人越早出价越可能排在人机前面。
func botBidAt(start time.Time, length time.Duration, now time.Time, randN func(int64) int64) time.Time {
	if length <= 0 {
		return now
	}
	if at := start.Add(time.Duration(randN(int64(length) + 1))); at.Before(now) {
		return at
	}
	return now
}

// scanOrders 开箱时的扫描顺序, 按位置从上到下、从左到右, 返回每件藏品的顺序, 从 1 开始
func scanOrders(pieces []venue.Piece) []int32 {
	indexes := make([]int, len(pieces))
	for i := range indexes {
		indexes[i] = i
	}
	slices.SortFunc(indexes, func(a, b int) int {
		return cmp.Or(cmp.Compare(pieces[a].Y, pieces[b].Y), cmp.Compare(pieces[a].X, pieces[b].X))
	})
	orders := make([]int32, len(pieces))
	for order, i := range indexes {
		orders[i] = int32(order + 1)
	}
	return orders
}
