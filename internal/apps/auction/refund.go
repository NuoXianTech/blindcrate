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
	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"gorm.io/gorm"
)

// refund 退还 p 的入场代价并清空 EntryCost, 已下架或已删除的物品按当前回收价折成货币
func (st *state) refund(tx *gorm.DB, p *Player) error {
	if p.EntryCost.IsEmpty() {
		return nil
	}
	bundle, err := reward.Deliverable(tx, p.EntryCost, nil)
	if err != nil {
		return err
	}
	if err := st.applyReward(tx, p, bundle, BizRefund, "refund"); err != nil {
		return err
	}
	p.EntryCost = reward.Bundle{}
	return tx.Model(p).Select("entry_cost").Updates(p).Error
}

// refundUses 退还 p 在 uses 中用掉的道具, 已下架或已删除的按当前回收价折成货币
func (st *state) refundUses(tx *gorm.DB, p *Player, uses []Use) error {
	items := map[uint64]int64{}
	for _, use := range uses {
		if use.Seat == p.Seat {
			items[use.ItemID]++
		}
	}
	if len(items) == 0 {
		return nil
	}
	result, replayed, err := effect.Refund(tx, &effect.RefundRequest{
		UserID:         p.UserID,
		Items:          items,
		BizID:          st.match.PublicID.String(),
		IdempotencyKey: matchKey(st.match.ID, "use_refund", p.UserID),
		Remark:         remarkOf(st.auction.Venue.Name, st.kind()),
	})
	if err != nil {
		return err
	}
	pushResult(tx, result, replayed)
	return nil
}
