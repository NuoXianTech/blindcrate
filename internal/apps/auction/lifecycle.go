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
	"math/rand/v2"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
)

// OnTimeout 出价阶段到期时没提交的真人视为不加价, 判定本轮; 开箱阶段到期时仓库已结算则对局结束, 否则开拍下一个拍品
func (vm *venueMode) OnTimeout(tx *gorm.DB, m *match.Match, _ []match.Player) (*match.Phase, error) {
	st, err := loadState(tx, m)
	if err != nil {
		return nil, err
	}
	switch m.Phase {
	case PhaseBidding:
		return st.resolveRound(tx, true)
	case PhaseReveal:
		if st.auction.Outcome != "" {
			return &match.Phase{Finish: true}, nil
		}
		return st.startLot(tx)
	}
	return nil, fmt.Errorf("auction: unknown phase %s of match %d", m.Phase, m.ID)
}

// OnCancel 仓库还没结算时取消: 已结算的拍品不变; 还没有拍品成交时退还正式局真人的入场代价;
// 退还还没结算的拍品上用掉的道具, 解冻剩余的带入资金。仓库已结算(最后的开箱阶段)时什么都不做
func (vm *venueMode) OnCancel(tx *gorm.DB, m *match.Match, _ []match.Player) error {
	st, err := loadState(tx, m)
	if err != nil {
		return err
	}
	a := &st.auction
	if a.Outcome != "" {
		return nil
	}
	uses, err := loadUses(tx, m.ID)
	if err != nil {
		return err
	}
	open := slices.DeleteFunc(slices.Clone(uses), func(u Use) bool { return st.lots[u.LotNo-1].Outcome != "" })
	sold := st.soldLots()
	for i := range st.players {
		p := &st.players[i]
		p.Profit = st.wonProfit(p.Seat)
		if err := tx.Model(p).Select("profit").Updates(p).Error; err != nil {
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
		if err := st.refundUses(tx, p, open); err != nil {
			return err
		}
		if err := st.release(tx, p, p.Frozen-p.Spent); err != nil {
			return err
		}
	}
	now := time.Now()
	if lot := st.lot; lot.Outcome == "" {
		lot.Outcome, lot.SettledAt, lot.Contenders = OutcomeCancelled, &now, []int16{}
		if err := tx.Model(lot).Select("outcome", "settled_at", "contenders").Updates(lot).Error; err != nil {
			return err
		}
	}
	a.Outcome, a.SettledAt = OutcomeCancelled, &now
	return tx.Model(a).Select("outcome", "settled_at").Updates(a).Error
}

// biddingPhase 第 round 轮出价, round 为仓库内的轮次
func biddingPhase(rule *venue.AuctionRule, round int32) *match.Phase {
	return &match.Phase{Name: PhaseBidding, Round: round, Duration: time.Duration(rule.RoundSeconds) * time.Second}
}

// revealPhase 扫描完后只等拍品间隔，最后一个拍品改用结算展示时长并释放玩家。
func (st *state) revealPhase(round int32, scan time.Duration) *match.Phase {
	a := &st.auction
	last := st.lot.LotNo >= a.LotCount
	wait := a.Venue.GapSeconds
	if last {
		wait = a.Venue.Auction.RevealSeconds
	}
	// 与客户端的 scan_from 使用同一起点，结算写库耗时不延长开箱。
	endsAt := st.lot.SettledAt.Add(scan + time.Duration(wait)*time.Second)
	return &match.Phase{Name: PhaseReveal, Round: round, EndsAt: endsAt, Release: last}
}

// prepareBots 为所有机器座位预编译一次强类型决策器, 避免逐轮推进时反复 JSON 编解码参数; 编译失败时保留为决策错误由调用方记日志降级
func (st *state) prepareBots(s *warehouse) {
	for i := range st.players {
		p := &st.players[i]
		if p.UserID != 0 || s.Seats[i].Decide != nil {
			continue
		}
		decide, err := bot.Prepare[Observation, Decision](&p.Persona)
		if err != nil {
			prepErr := err
			s.Seats[i].Decide = func(Observation, *rand.Rand) (Decision, error) {
				return Decision{}, prepErr
			}
			continue
		}
		s.Seats[i].Decide = decide
	}
}

// lotSpec 当前拍品开拍时就确定的信息和已经公开的提示; 扫出的轮廓、提示和估值模型只有人机决策时用, 没有人机时不读
func (st *state) lotSpec(tx *gorm.DB) (lotSpec, error) {
	lot := st.lot
	spec := lotSpec{Rule: st.rule(), Grid: lot.Grid, Odds: lot.Odds, LotsLeft: st.auction.LotCount - lot.LotNo}
	for _, l := range st.lots[lot.LotNo:] {
		spec.Future += expectedValue(l.Odds)
	}
	if slices.ContainsFunc(st.players, func(p Player) bool { return p.UserID == 0 }) {
		spec.oddsModel = newOddsModel(lot.Odds)
		items, err := st.currentLotItems(tx)
		if err != nil {
			return lotSpec{}, err
		}
		spec.Outlines = outlines(items)
		if st.auction.Host != "" {
			hints, err := st.currentLotHints(tx)
			if err != nil {
				return lotSpec{}, err
			}
			spec.Hints = publicHints(hints)
		}
	}
	return spec, nil
}

// resolveRound 真人出价后结束本轮, 见 advance; 当前拍品的进度按出价记录恢复
func (st *state) resolveRound(tx *gorm.DB, waited bool) (*match.Phase, error) {
	lot := st.lot
	spec, err := st.lotSpec(tx)
	if err != nil {
		return nil, err
	}
	var bids []Bid
	if err := tx.Where("match_id = ? AND lot_no = ?", st.match.ID, lot.LotNo).Find(&bids).Error; err != nil {
		return nil, err
	}
	s := st.warehouse()
	s.resumeLot(spec, lot.FirstRound, lot.ExtraRounds, lot.Contenders, bids)
	return st.advance(tx, s, waited)
}

// advance 按 s 结束本轮(人机出价并判定, 见 warehouse.closeRound)并写入结果: 当前拍品成交或流拍时结算并进入开箱, 否则进入下一轮
//
// 最后一个拍品开箱时结算仓库，玩家可以离开去排下一局。
// 没有真人可以出价的轮次(只有人机并列的加轮、真人的剩余资金都不够起拍价)不等待超时, 直接结束下一轮。
// waited 为本轮是否等待过真人出价: 是时人机的出价时间见 botBidAt; 否则没有真人可比, 为现在。
func (st *state) advance(tx *gorm.DB, s *warehouse, waited bool) (*match.Phase, error) {
	st.prepareBots(s)
	lot := st.lot
	rule := st.rule()
	matchID, callerID, callerView := st.match.ID, st.callerID, st.callerView
	match.AfterCommit(tx, func(ctx context.Context) {
		view := pushViewsExcept(ctx, matchID, callerID)
		if callerView != nil {
			*callerView = view
		}
	})
	now := time.Now()
	var start time.Time
	var length time.Duration
	if waited && st.match.PhaseEndsAt != nil {
		length = time.Duration(rule.RoundSeconds) * time.Second
		start = st.match.PhaseEndsAt.Add(-length)
	}
	s.Clock = func() time.Time {
		if !waited {
			return time.Now()
		}
		return botBidAt(start, length, now, rand.Int64N)
	}
	for ; ; waited = false {
		res := s.closeRound()
		if err := st.saveBots(tx, s, &res); err != nil {
			return nil, err
		}

		if res.Verdict.Outcome != "" {
			if err := st.settleLot(tx, res.Verdict); err != nil {
				return nil, err
			}
			scan, err := st.lotScanDuration(tx)
			if err != nil {
				return nil, err
			}
			phase := st.revealPhase(res.Round, scan)
			if phase.Release {
				if err := st.settleWarehouse(tx); err != nil {
					return nil, err
				}
			}
			return phase, nil
		}

		lot.ExtraRounds, lot.Contenders = s.extra, s.contenders
		if lot.Contenders == nil {
			lot.Contenders = []int16{}
		}
		if err := tx.Model(lot).Select("contenders", "extra_rounds").Updates(lot).Error; err != nil {
			return nil, err
		}
		if s.Hosted {
			if err := st.recordHype(tx, res.Round, res.Raises, s.Hype); err != nil {
				return nil, err
			}
			if res.Hint {
				if err := st.hint(tx, s); err != nil {
					return nil, err
				}
			}
		}
		// 出价记录按 match.Round 写入, 阶段最终由 Advance 按返回值写入
		st.match.Round = s.Round
		clear(st.submitted)
		if s.humanCanBid() {
			return biddingPhase(&rule, s.Round), nil
		}
	}
}

// saveBots 批量写入人机在 res 这一轮的出价, 并将每个变动机器人的估值和出价合并为单次 UPDATE; 决策出错的人机记录日志并视为不加价
func (st *state) saveBots(tx *gorm.DB, s *warehouse, res *roundResult) error {
	for _, f := range res.Failed {
		logger.ErrorF(tx.Statement.Context, "[Auction] bot of seat %d in match %d failed to decide: %v", f.Seat, st.match.ID, f.Err)
	}
	raised := make([]int64, len(st.players))
	if len(res.Bots) > 0 {
		bids := make([]Bid, len(res.Bots))
		for k, b := range res.Bots {
			bids[k] = Bid{MatchID: st.match.ID, LotNo: st.lot.LotNo, Round: res.Round, Seat: b.Seat, Amount: b.Amount}
			if b.Amount > 0 {
				if idx := slices.IndexFunc(st.players, func(p Player) bool { return p.Seat == b.Seat }); idx >= 0 {
					raised[idx] = b.Amount
				}
			}
		}
		if err := tx.Create(&bids).Error; err != nil {
			return err
		}
	}
	var cols [3]string
	for i := range st.players {
		p := &st.players[i]
		if p.UserID != 0 {
			continue
		}
		n := 0
		if p.Estimate != s.Seats[i].Estimate {
			p.Estimate = s.Seats[i].Estimate
			cols[n] = "estimate"
			n++
		}
		if raised[i] > 0 {
			at := s.Seats[i].BidAt
			p.Bid, p.BidAt = raised[i], &at
			cols[n], cols[n+1] = "bid", "bid_at"
			n += 2
		}
		if n == 0 {
			continue
		}
		if err := tx.Model(p).Select(cols[:n]).Updates(p).Error; err != nil {
			return err
		}
	}
	return nil
}

// startLot 开拍下一个拍品(见 warehouse.openLot): 从上一个拍品的最后一轮之后开始, 清空每个人的出价和估值, 热度回落并给出第 1 轮的提示
func (st *state) startLot(tx *gorm.DB) (*match.Phase, error) {
	a := &st.auction
	if int(a.Lot) >= len(st.lots) {
		return nil, fmt.Errorf("auction: lot %d of match %d not found", a.Lot+1, a.MatchID)
	}
	s := st.warehouse()
	a.Lot++
	st.lot = &st.lots[a.Lot-1]

	// 新拍品尚未给出任何提示, 预置空缓存跳过 lotSpec 与 hint 中的空表查询
	st.lotHintsNo, st.lotHints = st.lot.LotNo, nil
	spec, err := st.lotSpec(tx)
	if err != nil {
		return nil, err
	}
	s.openLot(spec)

	st.lot.FirstRound = s.Round
	if err := tx.Model(st.lot).Select("first_round").Updates(st.lot).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(a).Select("lot").Updates(a).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&Player{}).Where("match_id = ?", a.MatchID).
		Updates(map[string]any{"bid": 0, "bid_at": nil, "estimate": 0}).Error; err != nil {
		return nil, err
	}
	for i := range st.players {
		st.players[i].Bid, st.players[i].BidAt, st.players[i].Estimate = 0, nil, 0
	}
	if s.Hosted {
		if err := st.recordHype(tx, 0, 0, s.Hype); err != nil {
			return nil, err
		}
		if err := st.hint(tx, s); err != nil {
			return nil, err
		}
	}

	st.match.Round = s.Round
	clear(st.submitted)
	if !s.humanCanBid() {
		return st.advance(tx, s, false)
	}
	match.AfterCommit(tx, func(ctx context.Context) { pushViews(ctx, st.match.ID) })
	rule := st.rule()
	return biddingPhase(&rule, s.Round), nil
}

// lotScanDuration 计算当前拍品的扫描总时长; 已缓存当前拍品藏品时在内存求和, 否则回退聚合 SQL
func (st *state) lotScanDuration(tx *gorm.DB) (time.Duration, error) {
	if st.lotItemsNo == st.lot.LotNo {
		var total int64
		for i := range st.lotItems {
			total += int64(st.lotItems[i].ScanMs)
		}
		return time.Duration(total) * time.Millisecond, nil
	}
	return scanDuration(tx, st.match.ID, st.lot.LotNo)
}

// scanDuration 开箱时扫描一个拍品的全部藏品的时长
func scanDuration(tx *gorm.DB, matchID uint64, lotNo int32) (time.Duration, error) {
	var total int64
	if err := tx.Model(&DepotItem{}).Where("match_id = ? AND lot_no = ?", matchID, lotNo).
		Select("COALESCE(SUM(scan_ms), 0)").Scan(&total).Error; err != nil {
		return 0, err
	}
	return time.Duration(total) * time.Millisecond, nil
}

// lotAction 拍品上资金变动的幂等键中的动作, 如 settle_2
func lotAction(action string, lotNo int32) string {
	return fmt.Sprintf("%s_%d", action, lotNo)
}
