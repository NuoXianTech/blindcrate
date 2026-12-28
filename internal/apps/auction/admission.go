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
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// CheckJoin 加入队列前检查排位没有因挂机禁赛, 地图和模式已开放、满足入场条件; 入场代价和带入资金在准入时检查
func (vm *venueMode) CheckJoin(ctx context.Context, userID uint64) error {
	if vm.kind == venue.ModeRanked {
		reason, err := ranked.AfkBanReason(ctx, userID)
		if err != nil {
			return err
		}
		if reason != "" {
			return match.Reject(reason)
		}
	}
	return vm.checkEntry(db.DB(ctx), userID)
}

// checkEntry 地图和模式已开放且满足入场条件, 否则返回 match.Reject 的错误
func (vm *venueMode) checkEntry(tx *gorm.DB, userID uint64) error {
	v := vm.venue
	if v.DeletedAt.Valid || !v.IsEnabled {
		return match.Reject(venue.VenueDisabled)
	}
	if !v.ModeEnabled(vm.kind) {
		return match.Reject(venue.ModeDisabled)
	}
	unmet, err := condition.FirstUnmet(tx, userID, v.Requirements)
	if err != nil {
		return err
	}
	if unmet != nil {
		return match.Reject(fmt.Sprintf(RequirementUnmet, unmet.Text))
	}
	return nil
}

// Admit 检查入场; 带入资金为玩家在这张地图选的金额(见 SetCarry), 没选过时为上限, 限制在 [起拍价, 上限] 内;
// 正式局扣入场费和入场代价, 再冻结带入资金, 可用余额不够时拒绝; 练习局不冻结
func (vm *venueMode) Admit(tx *gorm.DB, m *match.Match, userID uint64, ticket *match.AgentTicket) error {
	if err := vm.checkEntry(tx, userID); err != nil {
		return err
	}
	v := vm.venue
	carry, err := CarryOf(tx, userID, v)
	if err != nil {
		return err
	}
	player := &Player{MatchID: m.ID, UserID: userID, Carry: carry}
	practice, err := vm.practice(tx, userID)
	if err != nil {
		return err
	}
	if ticket != nil {
		if !acceptsPractice(ticket.PracticePolicy, practice) {
			return match.Reject("本局与指定的练习条件不符")
		}
		if !practice {
			left, err := AgentBudget(tx, ticket.Token)
			if err != nil {
				return err
			}
			if reason := BudgetReason(ticket.Token.Limits, left, v.BidCurrency, carry, v.Entry()); reason != "" {
				return match.Reject(reason)
			}
		}
	}
	if practice {
		player.IsPractice = true
		return tx.Create(player).Error
	}

	var balance wallet.Balance
	if err := tx.Where("user_id = ? AND currency = ?", userID, v.BidCurrency).Limit(1).Find(&balance).Error; err != nil {
		return err
	}
	// 先检查带入资金, 不够时不扣入场费
	if balance.Balance < carry+v.Auction.EntryFee {
		return &match.RejectedError{Reason: fmt.Sprintf(CarryShort, carry), Code: "INSUFFICIENT_FUNDS"}
	}
	bizID := m.PublicID.String()
	remark := remarkOf(v.Name, vm.kind)
	entry := v.Entry()
	result, replayed, err := reward.Apply(tx, &reward.ApplyRequest{
		UserID:         userID,
		Bundle:         entry.Negate(),
		BizType:        BizEntryFee,
		BizID:          bizID,
		IdempotencyKey: matchKey(m.ID, "entry", userID),
		Remark:         remark,
	})
	if err != nil {
		switch err.Error() {
		case wallet.InsufficientBalance, inventory.InsufficientQuantity:
			return match.Reject(EntryCostShort)
		}
		return err
	}
	pushResult(tx, result, replayed)

	txn, replayed, err := wallet.Change(tx, &wallet.ChangeRequest{
		UserID:         userID,
		Currency:       v.BidCurrency,
		Amount:         -carry,
		FrozenAmount:   carry,
		BizType:        BizCarryFreeze,
		BizID:          bizID,
		IdempotencyKey: matchKey(m.ID, "freeze", userID),
		Remark:         remark,
	})
	if err != nil {
		// 读余额之后被并发的出售等扣走了
		if err.Error() == wallet.InsufficientBalance {
			return &match.RejectedError{Reason: fmt.Sprintf(CarryShort, carry), Code: "INSUFFICIENT_FUNDS"}
		}
		return err
	}
	pushTransaction(tx, txn, replayed)

	player.EntryCost, player.Frozen = entry, carry
	return tx.Create(player).Error
}

// practice 是否改为练习局: 人机模式下地图只能练习, 或当天人机模式的净收益达到全局上限, 或在这张地图的净收益达到地图的上限
func (vm *venueMode) practice(tx *gorm.DB, userID uint64) (bool, error) {
	if vm.kind != venue.ModePve {
		return false, nil
	}
	v := vm.venue
	if v.Pve.PracticeOnly {
		return true, nil
	}
	caps, err := venue.PveProfitCaps(tx, userID, v, time.Now())
	if err != nil {
		return false, err
	}
	return venue.PracticeOnly(v.Pve.PracticeOnly, caps), nil
}
