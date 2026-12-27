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
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
)

// settleLot 结算当前拍品: 成交时从成交者冻结的带入资金中扣除成交价并发放藏品, 计入已花的资金; 练习局和人机只计入已花的资金
func (st *state) settleLot(tx *gorm.DB, result verdict) error {
	lot := st.lot
	now := time.Now()
	if result.Outcome == OutcomeSold {
		p := st.player(result.Winner)
		p.Spent += result.Price
		if err := tx.Model(p).Select("spent").Updates(p).Error; err != nil {
			return err
		}
		if p.UserID != 0 && !p.IsPractice {
			if err := st.changeWallet(tx, p, 0, -result.Price, BizBidSettle, lotAction("settle", lot.LotNo)); err != nil {
				return err
			}
			if err := st.grantDepot(tx, p, lot.LotNo); err != nil {
				return err
			}
		}
	}
	lot.Outcome, lot.WinnerSeat, lot.Price, lot.SettledAt, lot.Contenders = result.Outcome, result.Winner, result.Price, &now, []int16{}
	return tx.Model(lot).Select("outcome", "winner_seat", "price", "settled_at", "contenders").Updates(lot).Error
}

// soldLots 已成交的拍品数
func (st *state) soldLots() int32 {
	var n int32
	for _, l := range st.lots {
		if l.Outcome == OutcomeSold {
			n++
		}
	}
	return n
}

// wonProfit 座位 seat 拿下的拍品的价值 - 成交价之和
func (st *state) wonProfit(seat int16) int64 {
	var total int64
	for _, l := range st.lots {
		if l.Outcome == OutcomeSold && l.WinnerSeat == seat {
			total += l.Value - l.Price
		}
	}
	return total
}

// lotSeatBid 单个拍品中一个座位的最高出价聚合结果
type lotSeatBid struct {
	LotNo  int32
	Seat   int16
	Amount int64
}

// settleWarehouse 最后一个拍品结算后结算仓库: 写入盈亏和名次, 全部流拍时退还入场费和入场代价, 解冻剩余的带入资金, 写入统计;
// 排位至少成交一个拍品时结算段位分
//
// 练习局只计算盈亏和名次, 不变动资金也不写统计; 人机同。排位中挂机的真人计入统计, 提交后记录挂机次数。
func (st *state) settleWarehouse(tx *gorm.DB) error {
	a := &st.auction
	now := time.Now()
	sold := st.soldLots()
	var finals []lotSeatBid
	if err := tx.Model(&Bid{}).Where("match_id = ?", st.match.ID).
		Select("lot_no, seat, MAX(amount) AS amount").Group("lot_no, seat").Scan(&finals).Error; err != nil {
		return err
	}
	afk := st.afkUsers(finals)

	totals := make([]seatTotal, len(st.players))
	for i := range st.players {
		p := &st.players[i]
		// 入场费和入场代价在准入时已扣除, 不计入盈亏
		p.Profit = st.wonProfit(p.Seat)
		totals[i] = seatTotal{Seat: p.Seat, Profit: p.Profit, Gap: -1}
		var gap float64
		var n int
		for _, f := range finals {
			if value := st.lots[f.LotNo-1].Value; f.Seat == p.Seat && f.Amount > 0 && value > 0 {
				gap += math.Abs(float64(f.Amount-value)) / float64(value)
				n++
			}
		}
		if n > 0 {
			totals[i].Gap = gap / float64(n)
		}
	}
	var ranks map[int16]int16
	if sold > 0 {
		ranks = rankWarehouse(totals)
	}

	increments := make(map[uint64]stats.Values, len(st.players))
	for i := range st.players {
		p := &st.players[i]
		p.Rank = ranks[p.Seat]
		if err := tx.Model(p).Update("profit", p.Profit).Error; err != nil {
			return err
		}
		if p.UserID == 0 || p.IsPractice {
			continue
		}
		if sold == 0 {
			if err := st.refund(tx, p); err != nil {
				return err
			}
		}
		if err := st.release(tx, p, p.Frozen-p.Spent); err != nil {
			return err
		}

		values := stats.Values{stats.MetricMatches: 1, stats.MetricProfit(a.Venue.BidCurrency): p.Profit}
		if p.Rank == 1 {
			values[stats.MetricWins] = 1
		}
		var won int64
		for _, l := range st.lots {
			if l.Outcome == OutcomeSold && l.WinnerSeat == p.Seat {
				won++
			}
		}
		if won > 0 {
			values[MetricBidWon] = won
		}
		if slices.Contains(afk, p.UserID) {
			values[ranked.MetricAfk] = 1
		}
		increments[p.UserID] = values
	}
	if err := stats.AddBatch(tx, increments, stats.MatchScopes(a.Venue.Code, economyMode(st.kind())), now); err != nil {
		return err
	}
	if sold > 0 && st.kind() == venue.ModeRanked {
		if err := st.settleRatings(tx, ranks, now); err != nil {
			return err
		}
	}
	if len(afk) > 0 {
		matchID, publicID := st.match.ID, st.match.PublicID.String()
		match.AfterCommit(tx, func(ctx context.Context) { recordAfk(ctx, matchID, publicID, afk) })
	}
	if err := match.SetRanks(tx, st.match.ID, ranks); err != nil {
		return err
	}

	a.Outcome, a.SettledAt = OutcomeUnsold, &now
	if sold > 0 {
		a.Outcome = OutcomeSold
	}
	return tx.Model(a).Select("outcome", "settled_at").Updates(a).Error
}

// afkUsers 排位中整个仓库都没有提交出价的真人, 练习局和其他模式不算; 直接复用 finals 聚合结果避免重复扫 auction_bids
//
// 每轮都可以提交"不加价", 一次都没有提交说明人不在; 轮次到期时没提交的人没有出价记录。
func (st *state) afkUsers(finals []lotSeatBid) []uint64 {
	if st.kind() != venue.ModeRanked {
		return nil
	}
	active := make(map[int16]struct{}, len(st.players))
	for _, f := range finals {
		active[f.Seat] = struct{}{}
	}
	var afk []uint64
	for _, p := range st.players {
		if _, ok := active[p.Seat]; !ok && p.UserID != 0 && !p.IsPractice {
			afk = append(afk, p.UserID)
		}
	}
	return afk
}

// recordAfk 记录挂机次数, 达到次数时禁赛; 失败只记录日志, 只是少算一次
func recordAfk(ctx context.Context, matchID uint64, publicID string, userIDs []uint64) {
	for _, userID := range userIDs {
		ban, err := ranked.RecordAfk(ctx, userID, matchID, publicID)
		if err != nil {
			logger.ErrorF(ctx, "[Auction] record afk of user %d in match %d failed: %v", userID, matchID, err)
			continue
		}
		if ban > 0 {
			logger.InfoF(ctx, "[Auction] user %d is banned from ranked for %s after afk in match %d", userID, ban, matchID)
		}
	}
}

// settleRatings 按名次结算真人的段位分, 练习局不计分
func (st *state) settleRatings(tx *gorm.DB, ranks map[int16]int16, now time.Time) error {
	var results []ranked.Result
	for _, p := range st.players {
		if p.UserID != 0 && !p.IsPractice {
			results = append(results, ranked.Result{UserID: p.UserID, Rank: ranks[p.Seat]})
		}
	}
	changes, err := ranked.Settle(tx, now, results)
	if err != nil {
		return err
	}
	for i := range st.players {
		p := &st.players[i]
		change, ok := changes[p.UserID]
		if p.UserID == 0 || !ok {
			continue
		}
		p.RatingDelta, p.Rating = change.Delta, change.Rating
		if err := tx.Model(p).Select("rating_delta", "rating").Updates(p).Error; err != nil {
			return err
		}
	}
	return nil
}

// grantDepot 把拍品 lotNo 里的藏品发给成交者, 已下架或已删除的藏品按开局时的回收价折成货币
func (st *state) grantDepot(tx *gorm.DB, p *Player, lotNo int32) error {
	var (
		items []DepotItem
		err   error
	)
	if st.lot != nil && st.lot.LotNo == lotNo {
		items, err = st.currentLotItems(tx)
	} else {
		items, err = loadItems(tx, st.match.ID, lotNo)
	}
	if err != nil {
		return err
	}
	var bundle reward.Bundle
	prices := make(map[uint64]reward.CurrencyLine, len(items))
	for _, it := range items {
		bundle.Items = append(bundle.Items, reward.ItemLine{ItemID: it.ItemID, Quantity: 1})
		prices[it.ItemID] = reward.CurrencyLine{Currency: it.SellCurrency, Amount: it.SellPrice}
	}
	bundle, err = reward.Deliverable(tx, bundle, prices)
	if err != nil {
		return err
	}
	return st.applyReward(tx, p, bundle, BizReward, lotAction("reward", lotNo))
}

// release 解冻 p 剩余的带入资金
func (st *state) release(tx *gorm.DB, p *Player, amount int64) error {
	if amount <= 0 {
		return nil
	}
	return st.changeWallet(tx, p, amount, -amount, BizCarryRelease, "release")
}

// changeWallet 变动 p 的出价货币, 事务提交后推送
func (st *state) changeWallet(tx *gorm.DB, p *Player, amount, frozen int64, bizType, action string) error {
	txn, replayed, err := wallet.Change(tx, &wallet.ChangeRequest{
		UserID:         p.UserID,
		Currency:       st.auction.Venue.BidCurrency,
		Amount:         amount,
		FrozenAmount:   frozen,
		BizType:        bizType,
		BizID:          st.match.PublicID.String(),
		IdempotencyKey: matchKey(st.match.ID, action, p.UserID),
		Remark:         remarkOf(st.auction.Venue.Name, st.kind()),
	})
	if err != nil {
		return err
	}
	pushTransaction(tx, txn, replayed)
	return nil
}

// applyReward 给 p 发放一组货币和物品, 事务提交后推送
func (st *state) applyReward(tx *gorm.DB, p *Player, bundle reward.Bundle, bizType, action string) error {
	result, replayed, err := reward.Apply(tx, &reward.ApplyRequest{
		UserID:         p.UserID,
		Bundle:         bundle,
		BizType:        bizType,
		BizID:          st.match.PublicID.String(),
		IdempotencyKey: matchKey(st.match.ID, action, p.UserID),
		Remark:         remarkOf(st.auction.Venue.Name, st.kind()),
	})
	if err != nil {
		return err
	}
	pushResult(tx, result, replayed)
	return nil
}

// pushResult 事务提交后推送余额和物品变动, 重放时不推送
func pushResult(tx *gorm.DB, result *reward.Result, replayed bool) {
	if !replayed {
		match.AfterCommit(tx, result.Push)
	}
}

// pushTransaction 事务提交后推送余额变动, 重放时不推送
func pushTransaction(tx *gorm.DB, txn *wallet.Transaction, replayed bool) {
	if !replayed {
		match.AfterCommit(tx, func(ctx context.Context) { wallet.PushChanges(ctx, txn) })
	}
}

// matchKey 对局中资金变动的幂等键, 如 match:42:entry:7
func matchKey(matchID uint64, action string, userID uint64) string {
	return fmt.Sprintf("match:%d:%s:%d", matchID, action, userID)
}

// economyMode AI 专场与人机模式共用每日全局和分地图统计，切换队列不会重置额度。
func economyMode(kind string) string {
	if kind == venue.ModeAI {
		return venue.ModePve
	}
	return kind
}

// kind 这局的模式, 即玩法代码中冒号之前的部分
func (st *state) kind() string {
	kind, _, _ := strings.Cut(st.match.Mode, ":")
	return kind
}

// remarkOf 资金流水的备注, 如 "码头仓库·人机"
func remarkOf(venueName, kind string) string {
	return venueName + "·" + venue.ModeName(kind)
}
