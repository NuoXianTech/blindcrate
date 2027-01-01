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

// CheckJoin 入队前检查禁赛、入场条件和所需资产，不扣费或冻结。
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
	_, err := vm.checkEntry(db.DB(ctx), userID, nil)
	return err
}

// checkEntry 入队和开局各按当前的带入设置、练习资格和可用资产检查一次。
func (vm *venueMode) checkEntry(tx *gorm.DB, userID uint64, ticket *match.AgentTicket) (*Player, error) {
	v := vm.venue
	if v.DeletedAt.Valid || !v.IsEnabled {
		return nil, match.Reject(venue.VenueDisabled)
	}
	if !v.ModeEnabled(vm.kind) {
		return nil, match.Reject(venue.ModeDisabled)
	}
	decision, err := v.Requirements.Check(tx, userID, condition.Entry, time.Now())
	if err != nil {
		return nil, err
	}
	if !decision.Met {
		return nil, match.Reject(fmt.Sprintf(RequirementUnmet, decision.Failure.Text))
	}
	carry, err := CarryOf(tx, userID, v)
	if err != nil {
		return nil, err
	}
	practice, err := vm.practice(tx, userID)
	if err != nil {
		return nil, err
	}
	if ticket != nil && !acceptsPractice(ticket.PracticePolicy, practice) {
		return nil, match.Reject("本局与指定的练习条件不符")
	}
	player := &Player{UserID: userID, Carry: carry, IsPractice: practice}
	if practice {
		return player, nil
	}
	player.EntryCost = v.Entry()
	if ticket != nil {
		left, err := AgentBudget(tx, ticket.Token)
		if err != nil {
			return nil, err
		}
		if reason := BudgetReason(ticket.Token.Limits, left, v.BidCurrency, carry, player.EntryCost); reason != "" {
			return nil, match.Reject(reason)
		}
	}
	check, err := CheckEntryCost(tx, userID, v.BidCurrency, carry, venue.EntryLines(player.EntryCost))
	if err != nil {
		return nil, err
	}
	if !check.Funded {
		return nil, insufficientFunds(fmt.Sprintf(CarryShort, carry))
	}
	if len(check.Missing) > 0 {
		return nil, insufficientFunds(EntryCostShort)
	}
	return player, nil
}

func insufficientFunds(reason string) error {
	return &match.RejectedError{Reason: reason, Code: "INSUFFICIENT_FUNDS"}
}

// Admit 在开局事务内重新检查，正式局扣除入场代价并冻结带入资金。
func (vm *venueMode) Admit(tx *gorm.DB, m *match.Match, userID uint64, ticket *match.AgentTicket) error {
	player, err := vm.checkEntry(tx, userID, ticket)
	if err != nil {
		return err
	}
	player.MatchID = m.ID
	if player.IsPractice {
		return tx.Create(player).Error
	}
	v := vm.venue
	carry := player.Carry
	bizID := m.PublicID.String()
	remark := remarkOf(v.Name, vm.kind)
	result, replayed, err := reward.Apply(tx, &reward.ApplyRequest{
		UserID:         userID,
		Bundle:         player.EntryCost.Negate(),
		BizType:        BizEntryFee,
		BizID:          bizID,
		IdempotencyKey: matchKey(m.ID, "entry", userID),
		Remark:         remark,
	})
	if err != nil {
		switch err.Error() {
		case wallet.InsufficientBalance, inventory.InsufficientQuantity:
			return insufficientFunds(EntryCostShort)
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
			return insufficientFunds(fmt.Sprintf(CarryShort, carry))
		}
		return err
	}
	pushTransaction(tx, txn, replayed)

	player.Frozen = carry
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
