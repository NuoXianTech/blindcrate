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

package shop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Refund 管理员退款: 退还价格并收回商品, 恢复库存和购买时所在周期的限购数量, 并发送退款通知邮件, 返回退款后的订单
//
// 价格中已下架或已删除的物品按回收价折成货币退还; 用户的货币或物品不足以收回商品时返回 RefundInsufficient。
func Refund(ctx context.Context, operatorID, orderID uint64) (*Order, error) {
	var (
		order  Order
		result *reward.Result
		sent   *mailbox.Sent
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 先无锁查询订单所属用户, 再按与 Purchase 一致的顺序先拿用户咨询锁、后锁订单行, 防止与并发购买互相死锁
		var userIDs []uint64
		if err := tx.Model(&Order{}).Where("id = ?", orderID).Pluck("user_id", &userIDs).Error; err != nil {
			return err
		}
		if len(userIDs) == 0 {
			return fault.NotFound(OrderNotFound)
		}
		if err := db.Lock(tx, userLockKey(userIDs[0])); err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", orderID).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound(OrderNotFound)
			}
			return err
		}
		if order.Status != StatusPaid {
			return fault.Conflict(OrderRefunded)
		}
		bundle, err := reward.Deliverable(tx, order.Price, nil)
		if err != nil {
			return err
		}
		refundedPrice := bundle.Clone()
		bundle.Add(order.Goods.Negate())
		bizID := strconv.FormatUint(order.ID, 10)
		if result, _, err = reward.Apply(tx, &reward.ApplyRequest{
			UserID:         order.UserID,
			Bundle:         bundle,
			BizType:        BizRefund,
			BizID:          bizID,
			IdempotencyKey: "shop:" + bizID + ":refund",
			OperatorID:     operatorID,
			Remark:         order.Name,
		}); err != nil {
			if reward.FailureOf(err) == reward.Unavailable {
				return fault.Conflict(RefundUnavailable)
			}
			switch err.Error() {
			case wallet.InsufficientBalance, inventory.InsufficientQuantity:
				return fault.Conflict(RefundInsufficient)
			}
			return err
		}

		now := time.Now()
		order.Status = StatusRefunded
		order.RefundedAt = &now
		order.RefundedBy = operatorID
		if err := tx.Save(&order).Error; err != nil {
			return err
		}

		// 按购买时间减去这一单的份数, 退还的是下单当天、当周和当时赛季的限购
		if err := stats.Add(tx, order.UserID, []string{stats.ScopeAll}, order.CreatedAt, stats.Values{Metric(order.ItemCode): -order.Quantity}); err != nil {
			return err
		}
		var refundedText string
		if !refundedPrice.IsEmpty() {
			lines, err := reward.Lines(tx, refundedPrice)
			if err != nil {
				return err
			}
			refundedText = reward.FormatLines(lines[0])
		}
		if sent, err = mailbox.Send(tx, []mailbox.Mail{{
			UserID:   order.UserID,
			Source:   SourceRefund,
			SourceID: bizID,
			Title:    refundMailTitle,
			Content:  refundMailContent(&order, refundedText),
		}}); err != nil {
			return err
		}

		// 商品可能已删除, 用原生 SQL 绕过软删除; 与购买一致放在事务末尾且不改 updated_at
		return tx.Exec("UPDATE shop_items SET sold = sold - ?, stock = stock + ? WHERE id = ?",
			order.Quantity, order.Quantity, order.ShopItemID).Error
	})
	if err != nil {
		return nil, err
	}
	result.Push(ctx)
	sent.Push(ctx)
	return &order, nil
}

// refundMailContent 构造管理员退款通知邮件正文
func refundMailContent(order *Order, refundedText string) string {
	if refundedText == "" {
		return fmt.Sprintf("你在商城购买的「%s」×%d(订单 #%d)已由管理员办理退款, 对应商品已收回。",
			order.Name, order.Quantity, order.ID)
	}
	return fmt.Sprintf("你在商城购买的「%s」×%d(订单 #%d)已由管理员办理退款, 退还 %s, 对应商品已收回。",
		order.Name, order.Quantity, order.ID, refundedText)
}
