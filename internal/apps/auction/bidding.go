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
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"gorm.io/gorm"
)

// canBid p 在本轮是否可以出价: 加轮时只有并列最高的人可以, 剩余资金不够当前拍品的起拍价时不能出价
func (st *state) canBid(p *Player) bool {
	return st.lot.CanBid(p.Seat) && p.Remaining() >= st.lot.StartPrice
}

// allSubmitted 本轮可以出价的真人是否都已出价
func (st *state) allSubmitted() bool {
	for i := range st.players {
		p := &st.players[i]
		if p.UserID != 0 && st.canBid(p) && !st.submitted[p.Seat] {
			return false
		}
	}
	return true
}

// placeBid 记录 p 本轮的出价, 高于当前出价时更新当前出价和提交时间
func (st *state) placeBid(tx *gorm.DB, p *Player, amount int64, at time.Time) error {
	if err := tx.Create(&Bid{MatchID: st.match.ID, LotNo: st.lot.LotNo, Round: st.match.Round, Seat: p.Seat, Amount: amount}).Error; err != nil {
		return err
	}
	st.submitted[p.Seat] = true
	if amount <= p.Bid {
		return nil
	}
	p.Bid, p.BidAt = amount, &at
	return tx.Model(p).Select("bid", "bid_at").Updates(p).Error
}

// bidError 出价或使用道具被拒绝, 原因展示给玩家
type bidError struct {
	reason string
}

func (e *bidError) Error() string { return e.reason }

// Kind 错误的类别, 见 fault
func (e *bidError) Kind() fault.Kind { return fault.KindForbidden }

// rejectBid 拒绝出价或使用道具
func rejectBid(format string, args ...any) error {
	if len(args) == 0 {
		return &bidError{reason: format}
	}
	return &bidError{reason: fmt.Sprintf(format, args...)}
}

// checkControl 在对局锁内校验来源。网页需明确确认共同操作，不能指定智能体密钥。
func checkControl(tx *gorm.DB, m *match.Match, players []match.Player, uid, tokenID uint64, shared, usingItem bool) error {
	i := slices.IndexFunc(players, func(p match.Player) bool { return p.UserID == uid })
	if i < 0 || uid == 0 {
		return rejectBid(match.MatchNotFound)
	}
	owner := players[i].AgentTokenID
	if tokenID != 0 {
		if owner != tokenID {
			return rejectBid(match.MatchNotFound)
		}
		_, err := match.AuthorizeAgent(tx, m.Mode, tokenID, uid, usingItem)
		return err
	}
	if owner != 0 && !shared {
		return rejectBid("智能体正在操作，请先开启共同操作")
	}
	return nil
}

// BidRequest 出价
type BidRequest struct {
	SharedControl bool           `json:"shared_control"`
	AgentTokenID  uint64         `json:"-"` // 仅 MCP 入口设置，客户端不能指定
	MatchID       match.PublicID `json:"match_id" swaggertype:"string"`
	Round         int32          `json:"round"`  // 出价的轮次, 与当前轮次不一致时拒绝, 避免上一轮的出价落到下一轮
	Amount        int64          `json:"amount"` // 0 表示不加价; 否则不低于当前拍品的起拍价和自己之前的出价, 不超过剩余资金
}

// loadBiddingState 校验用户是否在出价阶段的当前轮次中, 并加载暗拍状态和该玩家的座位号
func loadBiddingState(tx *gorm.DB, m *match.Match, players []match.Player, userID uint64, round int32) (*state, int16, error) {
	var seat int16
	for _, player := range players {
		if !player.IsBot() && player.UserID == userID {
			seat = player.Seat
		}
	}
	if seat == 0 {
		return nil, 0, rejectBid(match.MatchNotFound)
	}
	if m.Phase != PhaseBidding {
		return nil, 0, rejectBid(NotBidding)
	}
	if m.Round != round || (m.PhaseEndsAt != nil && time.Now().After(*m.PhaseEndsAt)) {
		return nil, 0, rejectBid(RoundClosed)
	}
	st, err := loadState(tx, m)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, rejectBid(match.MatchNotFound)
	}
	if err != nil {
		return nil, 0, err
	}
	return st, seat, nil
}

// wrapBidAdvanceErr 把对局推进层返回的不可操作错误转换为可展示给玩家的 *bidError
func wrapBidAdvanceErr(err error) error {
	switch err.Error() {
	case match.MatchNotFound, match.MatchNotPlaying:
		return &bidError{reason: err.Error()}
	}
	return err
}

// PlaceBid 真人出价, 本轮可以出价的真人都提交后立即判定本轮, 返回出价后自己的视角
//
// 不满足出价规则时返回 *bidError, 原因可以直接展示。
func PlaceBid(ctx context.Context, userID uint64, req *BidRequest) (*AuctionView, error) {
	var pushedView *AuctionView
	_, err := match.AdvanceForPlayer(ctx, userID, req.MatchID, func(tx *gorm.DB, m *match.Match, players []match.Player) (*match.Phase, error) {
		if err := checkControl(tx, m, players, userID, req.AgentTokenID, req.SharedControl, false); err != nil {
			return nil, err
		}
		st, seat, err := loadBiddingState(tx, m, players, userID, req.Round)
		if err != nil {
			return nil, err
		}

		p := st.player(seat)
		lot := st.lot
		switch {
		case !lot.CanBid(seat):
			return nil, rejectBid(NotContender)
		case p.Remaining() < lot.StartPrice:
			return nil, rejectBid(RemainingShort, lot.StartPrice)
		case st.submitted[seat]:
			return nil, rejectBid(AlreadyBid)
		case req.Amount == 0:
		case req.Amount < lot.StartPrice:
			return nil, rejectBid(BidTooLow, lot.StartPrice)
		case req.Amount < p.Bid:
			return nil, rejectBid(BidBelowPrevious, p.Bid)
		case req.Amount > p.Remaining():
			return nil, rejectBid(BidOverCarry, p.Remaining())
		}
		if err := st.placeBid(tx, p, req.Amount, time.Now()); err != nil {
			return nil, err
		}
		if !st.allSubmitted() {
			return nil, nil
		}
		st.callerID = userID
		st.callerView = &pushedView
		return st.resolveRound(tx, true)
	})
	if err != nil {
		return nil, wrapBidAdvanceErr(err)
	}
	if pushedView == nil {
		pushedView, err = QueryAuction(ctx, userID, req.MatchID)
	}
	return syncAgentView(ctx, userID, req.AgentTokenID, pushedView, err)
}
