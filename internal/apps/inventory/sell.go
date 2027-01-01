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

package inventory

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/gin-gonic/gin/binding"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SellIncome 出售单在一种货币上的入账, 实际到账为 Amount - Fee
type SellIncome struct {
	Currency     string `json:"currency"`
	Amount       int64  `json:"amount"`        // 卖出金额, 未扣手续费
	Fee          int64  `json:"fee"`           // 手续费, 按卖出金额乘手续费率向下取整
	BalanceAfter int64  `json:"balance_after"` // 扣除手续费后的可用余额
}

// SellOrderDetail 出售单, 附带明细和各货币的入账
type SellOrderDetail struct {
	KeepOneCollectible bool            `json:"keep_one_collectible"`
	ID                 uint64          `json:"id"`
	FeeRate            int32           `json:"fee_rate"` // 出售时的手续费率, 单位为基点
	Items              []SellOrderItem `json:"items"`    // 按物品 ID 排序
	Incomes            []SellIncome    `json:"incomes"`  // 按货币代码排序
	CreatedAt          time.Time       `json:"created_at"`
}

// doSellItems 按物品当前的卖出价出售背包中的物品, 一次可以卖出多种物品, 全部成功或全部失败
//
// 请求需带上背包中看到的卖出货币和单价, 与当前不一致时返回 SellPriceChanged, 避免改价后按非预期的价格成交;
// 已删除的物品按占位物品的价格出售, 已下架的物品照常出售; 按经济设置中当前的手续费率扣除手续费,
// 请求带上手续费率时与当前不一致返回 SellFeeRateChanged。
// 幂等键在同一用户内只生效一次, 重复提交返回原出售单且 replayed 为 true, 内容不同时返回 IdempotencyConflict。
func doSellItems(ctx context.Context, userID uint64, req *SellItemsRequest) (*SellOrderDetail, bool, error) {
	return sellItems(ctx, userID, 0, req)
}

// SellCollectibles 仅供已授权的智能体使用。调用方只能提交看到的版本，不能指定收藏保护开关。
func SellCollectibles(ctx context.Context, userID, tokenID uint64, req *SellItemsRequest) (*SellOrderDetail, bool, error) {
	if tokenID == 0 || req == nil || req.GameSettingsVersion == nil || req.FeeRate == nil || binding.Validator.ValidateStruct(req) != nil {
		return nil, false, fault.Invalid(fault.InvalidParams)
	}
	return sellItems(ctx, userID, tokenID, req)
}

func sellItems(ctx context.Context, userID, tokenID uint64, req *SellItemsRequest) (*SellOrderDetail, bool, error) {
	var feeRate int32
	if tokenID == 0 {
		economySettings, err := settings.Economy.Get(ctx)
		if err != nil {
			return nil, false, err
		}
		feeRate = int32(economySettings.SellFeeRate)
	}

	// 按物品 ID 排序, 同一用户的并发出售按相同顺序锁背包行, 不会互相死锁
	lines := slices.Clone(req.Items)
	slices.SortFunc(lines, func(a, b SellItemsRequestItem) int {
		return cmp.Compare(a.ItemID, b.ItemID)
	})
	for i := 1; i < len(lines); i++ {
		if lines[i].ItemID == lines[i-1].ItemID {
			return nil, false, fault.Invalid(SellItemDuplicated)
		}
	}

	var (
		detail     *SellOrderDetail
		replayed   bool
		itemTxns   []*Transaction
		walletTxns []*wallet.Transaction
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 幂等: 同一个 key 的并发请求在咨询锁上排队, 后到的能看到先到的已提交出售单
		if err := db.Lock(tx, fmt.Sprintf("inventory_sell:%d:%s", userID, req.IdempotencyKey)); err != nil {
			return err
		}
		if tokenID != 0 {
			token, err := agent.Active(tx, tokenID, userID)
			if err != nil {
				return err
			}
			cfg, err := settings.Agent.Load(tx)
			if err != nil {
				return err
			}
			if !token.Capabilities(cfg).SellCollectibles {
				return fault.Forbidden(SaleDenied)
			}
		}
		var existing SellOrder
		if err := tx.Where("user_id = ? AND idempotency_key = ?", userID, req.IdempotencyKey).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if existing.ID != 0 {
			if existing.AgentTokenID != tokenID {
				return fault.Conflict(IdempotencyConflict)
			}
			details, err := loadSellOrders(tx, []SellOrder{existing})
			if err != nil {
				return err
			}
			if !details[0].sameItems(lines) {
				return fault.Conflict(IdempotencyConflict)
			}
			detail, replayed = &details[0], true
			return nil
		}
		// 重放时返回原出售单, 不比较手续费率
		if err := playersettings.Lock(tx, userID); err != nil {
			return err
		}
		preferences, err := playersettings.Read(tx, userID)
		if err != nil {
			return err
		}
		if req.GameSettingsVersion != nil && *req.GameSettingsVersion != preferences.Version {
			return fault.Conflict(playersettings.Changed)
		}
		if tokenID != 0 {
			economy, err := settings.Economy.Load(tx)
			if err != nil {
				return err
			}
			feeRate = int32(economy.SellFeeRate)
		}
		if req.FeeRate != nil && *req.FeeRate != feeRate {
			return fault.Conflict(SellFeeRateChanged)
		}

		detail, itemTxns, walletTxns, err = sell(tx, userID, tokenID, req.IdempotencyKey, feeRate, preferences.KeepOneCollectible, lines)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	PushChanges(ctx, itemTxns...)
	wallet.PushChanges(ctx, walletTxns...)
	return detail, replayed, nil
}

func saleItems(tx *gorm.DB, ids []uint64, collectiblesOnly bool) (map[uint64]*item.Item, error) {
	if !collectiblesOnly {
		return item.Resolve(tx, ids)
	}
	// 直接检查实时类别和售价，防止缓存过期或占位物品绕过藏品授权。
	var rows []*item.Item
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id IN ? AND category=?", ids, item.CategoryCollectible).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) != len(ids) {
		return nil, fault.Forbidden("智能体仅可出售未删除的藏品")
	}
	items := make(map[uint64]*item.Item, len(rows))
	for _, row := range rows {
		items[row.ID] = row
	}
	return items, nil
}

// sell 创建出售单, 扣除物品后按货币汇总入账, 再按手续费率扣除手续费, lines 需已按物品 ID 排序且不重复
//
// 返回出售单以及产生的背包流水和余额流水, 流水用于提交后推送。
func sell(tx *gorm.DB, userID, tokenID uint64, idempotencyKey string, feeRate int32, keepOne bool, lines []SellItemsRequestItem) (*SellOrderDetail, []*Transaction, []*wallet.Transaction, error) {
	ids := make([]uint64, len(lines))
	for i := range lines {
		ids[i] = lines[i].ItemID
	}

	items, err := saleItems(tx, ids, tokenID != 0)
	if err != nil {
		return nil, nil, nil, err
	}

	order := &SellOrder{UserID: userID, AgentTokenID: tokenID, IdempotencyKey: idempotencyKey, FeeRate: feeRate, KeepOneCollectible: keepOne}
	if err := tx.Create(order).Error; err != nil {
		// 咨询锁之外的兜底, 正常不会走到
		if db.IsUniqueViolation(err) {
			return nil, nil, nil, fault.Conflict(DuplicateRequest)
		}
		return nil, nil, nil, err
	}
	bizID := strconv.FormatUint(order.ID, 10)

	orderItems := make([]SellOrderItem, len(lines))
	itemTxns := make([]*Transaction, 0, len(lines))
	incomes := map[string]int64{}
	var batchID uint64
	for i, line := range lines {
		target := items[line.ItemID]
		if target.SellPrice <= 0 {
			return nil, nil, nil, fault.Invalid(ItemNotSellable)
		}
		if target.SellCurrency != line.SellCurrency || target.SellPrice != line.SellPrice {
			return nil, nil, nil, fault.Conflict(SellPriceChanged)
		}

		// 先比较再相乘, 避免数量乘单价溢出
		if line.Quantity > wallet.MaxAmount/target.SellPrice {
			return nil, nil, nil, fault.Invalid(SellAmountExceeded)
		}
		amount := line.Quantity * target.SellPrice
		if incomes[target.SellCurrency] > wallet.MaxAmount-amount {
			return nil, nil, nil, fault.Invalid(SellAmountExceeded)
		}
		incomes[target.SellCurrency] += amount

		itemTxn, _, err := Change(tx, &ChangeRequest{
			UserID:   userID,
			ItemID:   line.ItemID,
			Quantity: -line.Quantity,
			BizType:  BizItemSell,
			BizID:    bizID,
			BatchID:  batchID,
		})
		if err != nil {
			return nil, nil, nil, err
		}
		// Change 的原子 UPDATE 持有背包行锁直到事务结束, 检查失败时整单回滚。
		if keepOne && target.Category == item.CategoryCollectible && !target.IsPlaceholder && itemTxn.QuantityAfter < 1 {
			return nil, nil, nil, fault.Conflict(CollectibleReserved)
		}
		if batchID == 0 {
			batchID = itemTxn.ID // 一次出售多种物品, 背包记录中合并为一条
		}
		itemTxns = append(itemTxns, itemTxn)
		orderItems[i] = SellOrderItem{
			OrderID:      order.ID,
			ItemID:       line.ItemID,
			ItemName:     target.Name,
			Quantity:     line.Quantity,
			SellCurrency: target.SellCurrency,
			SellPrice:    target.SellPrice,
			Amount:       amount,
		}
	}
	if err := tx.Create(&orderItems).Error; err != nil {
		return nil, nil, nil, err
	}

	// 按货币代码顺序入账, 与背包行同理, 固定加锁顺序; 手续费单独记一条流水, 便于统计回收的金额
	detail := &SellOrderDetail{ID: order.ID, FeeRate: feeRate, KeepOneCollectible: keepOne, Items: orderItems, CreatedAt: order.CreatedAt}
	walletTxns := make([]*wallet.Transaction, 0, len(incomes)*2)
	for _, currency := range slices.Sorted(maps.Keys(incomes)) {
		txn, _, err := wallet.Change(tx, &wallet.ChangeRequest{
			UserID:   userID,
			Currency: currency,
			Amount:   incomes[currency],
			BizType:  BizItemSell,
			BizID:    bizID,
		})
		if err != nil {
			return nil, nil, nil, err
		}
		walletTxns = append(walletTxns, txn)
		income := SellIncome{Currency: currency, Amount: txn.Amount, BalanceAfter: txn.BalanceAfter}

		// 金额不超过 wallet.MaxAmount, 乘以费率不会溢出
		if income.Fee = incomes[currency] * int64(feeRate) / 10000; income.Fee > 0 {
			feeTxn, _, err := wallet.Change(tx, &wallet.ChangeRequest{
				UserID:   userID,
				Currency: currency,
				Amount:   -income.Fee,
				BizType:  BizItemSellFee,
				BizID:    bizID,
			})
			if err != nil {
				return nil, nil, nil, err
			}
			walletTxns = append(walletTxns, feeTxn)
			income.BalanceAfter = feeTxn.BalanceAfter
		}
		detail.Incomes = append(detail.Incomes, income)
	}
	return detail, itemTxns, walletTxns, nil
}

// sameItems 幂等键重放时校验出售内容一致, lines 已按物品 ID 排序
func (d *SellOrderDetail) sameItems(lines []SellItemsRequestItem) bool {
	return slices.EqualFunc(d.Items, lines, func(orderItem SellOrderItem, line SellItemsRequestItem) bool {
		return orderItem.ItemID == line.ItemID &&
			orderItem.Quantity == line.Quantity &&
			orderItem.SellCurrency == line.SellCurrency &&
			orderItem.SellPrice == line.SellPrice
	})
}

// loadSellOrders 补全出售单的明细和入账, 保持 orders 的顺序
func loadSellOrders(tx *gorm.DB, orders []SellOrder) ([]SellOrderDetail, error) {
	details := make([]SellOrderDetail, len(orders))
	if len(orders) == 0 {
		return details, nil
	}
	byID := make(map[uint64]*SellOrderDetail, len(orders))
	ids := make([]uint64, len(orders))
	bizIDs := make([]string, len(orders))
	for i := range orders {
		details[i] = SellOrderDetail{ID: orders[i].ID, FeeRate: orders[i].FeeRate, KeepOneCollectible: orders[i].KeepOneCollectible, Items: []SellOrderItem{}, Incomes: []SellIncome{}, CreatedAt: orders[i].CreatedAt}
		byID[orders[i].ID] = &details[i]
		ids[i] = orders[i].ID
		bizIDs[i] = strconv.FormatUint(orders[i].ID, 10)
	}

	var orderItems []SellOrderItem
	if err := tx.Where("order_id IN ?", ids).Order("id").Find(&orderItems).Error; err != nil {
		return nil, err
	}
	for _, orderItem := range orderItems {
		detail := byID[orderItem.OrderID]
		detail.Items = append(detail.Items, orderItem)
	}

	// 每种货币的手续费流水紧跟在入账流水之后, 按 ID 顺序合并到同一条入账上
	var txns []wallet.Transaction
	if err := tx.Where("biz_type IN ? AND biz_id IN ?", []string{BizItemSell, BizItemSellFee}, bizIDs).Order("id").Find(&txns).Error; err != nil {
		return nil, err
	}
	for _, txn := range txns {
		orderID, _ := strconv.ParseUint(txn.BizID, 10, 64)
		detail := byID[orderID]
		if txn.BizType == BizItemSell {
			detail.Incomes = append(detail.Incomes, SellIncome{Currency: txn.Currency, Amount: txn.Amount, BalanceAfter: txn.BalanceAfter})
			continue
		}
		income := &detail.Incomes[len(detail.Incomes)-1]
		income.Fee, income.BalanceAfter = -txn.Amount, txn.BalanceAfter
	}
	return details, nil
}

// QueryUserSellOrders 获取用户自己的出售单
func QueryUserSellOrders(ctx context.Context, userID uint64, req *ListSellOrdersRequest) (int64, []SellOrderDetail, error) {
	offset := (req.Current - 1) * req.Size

	query := db.DB(ctx).Model(&SellOrder{}).Where("user_id = ?", userID)
	if req.StartTime != nil {
		query = query.Where("created_at >= ?", *req.StartTime)
	}
	if req.EndTime != nil {
		query = query.Where("created_at < ?", *req.EndTime)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	var orders []SellOrder
	if err := query.Order("id DESC").Offset(offset).Limit(req.Size).Find(&orders).Error; err != nil {
		return 0, nil, err
	}
	details, err := loadSellOrders(db.DB(ctx), orders)
	if err != nil {
		return 0, nil, err
	}
	return total, details, nil
}
