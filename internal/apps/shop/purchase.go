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
	"reflect"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

func init() {
	audit.RegisterAction(ActionShopItemCreate, "新建商品")
	audit.RegisterAction(ActionShopItemUpdate, "修改商品")
	audit.RegisterAction(ActionShopItemDelete, "删除商品")
	audit.RegisterAction(ActionShopOrderRefund, "订单退款")
	reward.RegisterBizType(BizBuy, "商城购买")
	reward.RegisterBizType(BizGrant, "商城获得")
	reward.RegisterBizType(BizRefund, "商城退款")
	mailbox.RegisterSource(SourceRefund, "商城退款")
	upload.RegisterPurpose(ImagePurpose, true, false, 512)
	upload.RegisterReference("shop_items", "image_url")
	reward.RegisterBundleUsage("shop_items", "goods")
	reward.RegisterBundleUsage("shop_items", "price")
	reward.RegisterBundleUsage("shop_items", "original_price")
	condition.RegisterCurrencyUsage("shop_items", "requirements")
}

// userLockKey 同一用户购买与退款共用的事务级咨询锁名称
func userLockKey(userID uint64) string {
	return fmt.Sprintf("shop:%d", userID)
}

// PurchaseRequest 一次购买
type PurchaseRequest struct {
	AgentTokenID   uint64
	Version        string
	Guard          func(tx *gorm.DB, order *Order, replay bool) error
	Code           string
	Quantity       int64          // 份数, 1 到 MaxQuantity
	Price          *reward.Bundle // 玩家看到的一份的价格, 不为空时与当前价格不一致则拒绝
	IdempotencyKey string         // 同一用户内唯一, 重复提交返回原订单
}

// Purchase 购买商品, 返回订单; 同一个幂等键重复提交时返回原订单, replayed 为 true
//
// 一个事务内检查上架时间、库存、购买条件和限购, 扣价格、发商品、写订单、累加限购计数、扣库存, 任何一步失败整体回滚;
// 不能购买时返回 fault.KindForbidden 错误, 余额或物品不足时返回 wallet.InsufficientBalance 或 inventory.InsufficientQuantity。
func Purchase(ctx context.Context, userID uint64, req *PurchaseRequest) (*OrderView, bool, error) {
	if req.AgentTokenID != 0 && (req.Guard == nil || req.Price == nil || req.Version == "") {
		return nil, false, fault.Invalid(fault.InvalidParams)
	}
	if req.Quantity < 1 || req.Quantity > MaxQuantity {
		return nil, false, fault.Invalid(QuantityInvalid)
	}
	var (
		order    Order
		replayed bool
		results  []*reward.Result
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 同一用户的购买和退款在咨询锁上排队, 幂等键、限购计数都不会被并发请求绕过
		if err := db.Lock(tx, userLockKey(userID)); err != nil {
			return err
		}
		if err := tx.Where("user_id = ? AND idempotency_key = ?", userID, req.IdempotencyKey).Limit(1).Find(&order).Error; err != nil {
			return err
		}
		if order.ID != 0 {
			if !order.matchesPurchase(req) {
				return fault.Conflict(IdempotencyConflict)
			}
			replayed = true
			if req.Guard != nil {
				return req.Guard(tx, &order, true)
			}
			return nil
		}

		var err error
		results, err = purchase(tx, userID, req, &order)
		return err
	})
	if err = reward.MapFailure(err, fault.Forbidden(GoodsUnavailable), fault.Invalid(AmountTooLarge)); err != nil {
		return nil, false, err
	}
	reward.PushResults(ctx, results...)
	views, err := newOrderViews(db.DB(ctx), []Order{order})
	if err != nil {
		return nil, false, err
	}
	return &views[0], replayed, nil
}

func (order *Order) matchesPurchase(req *PurchaseRequest) bool {
	if order.AgentTokenID != req.AgentTokenID || order.ItemCode != req.Code || order.Quantity != req.Quantity {
		return false
	}
	if req.AgentTokenID == 0 {
		return true
	}
	// 智能体必须按原单价重试。比较订单快照，不读取可能已调整的商店价格。
	if req.Price == nil {
		return false
	}
	unit, err := req.Price.Normalize()
	return err == nil && reflect.DeepEqual(scale(unit, req.Quantity), order.Price)
}

// purchase 在已加锁的事务中完成一次购买, 把订单写入 order, 返回扣价格和发商品的结果, 用于提交后推送
//
// 不在事务开头锁定商品行, 而是先完成无锁校验、建单和用户资产变动, 最后在提交前通过带版本与库存条件的原子 UPDATE 扣减库存;
// 与退款保持相同的加锁顺序(用户订单/资产在前, shop_items 在最后), 既把热点商品行锁持有时间压缩到提交前瞬间, 又避免互相死锁。
func purchase(tx *gorm.DB, userID uint64, req *PurchaseRequest, order *Order) ([]*reward.Result, error) {
	var it Item
	if err := tx.Where("code = ?", req.Code).First(&it).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fault.NotFound(ItemNotFound)
		}
		return nil, err
	}
	now := time.Now()
	if !it.OnShelf(now) {
		return nil, fault.Forbidden(OffShelf)
	}
	if req.Version != "" && req.Version != it.UpdatedAt.UTC().Format(time.RFC3339Nano) {
		return nil, fault.Conflict(PriceChanged)
	}
	if req.Price != nil {
		seen, err := req.Price.Normalize()
		if err != nil || !reflect.DeepEqual(seen, it.Price) {
			return nil, fault.Conflict(PriceChanged)
		}
	}
	if it.Stock != nil && *it.Stock < req.Quantity {
		return nil, fault.Forbidden(SoldOut)
	}
	decision, err := it.Requirements.Check(tx, userID, condition.Purchase, now)
	if err != nil {
		return nil, err
	}
	if !decision.Met {
		return nil, fault.Forbidden(RequirementUnmet, decision.Failure.Text)
	}
	if err := checkLimits(tx, userID, &it, req.Quantity, now); err != nil {
		return nil, err
	}

	*order = Order{
		AgentTokenID:   req.AgentTokenID,
		UserID:         userID,
		IdempotencyKey: req.IdempotencyKey,
		ShopItemID:     it.ID,
		ItemCode:       it.Code,
		Name:           it.Name,
		Quantity:       req.Quantity,
		Price:          scale(it.Price, req.Quantity),
		Goods:          scale(it.Goods, req.Quantity),
		Status:         StatusPaid,
	}
	if req.Guard != nil {
		if err := req.Guard(tx, order, false); err != nil {
			return nil, err
		}
	}
	if err := tx.Create(order).Error; err != nil {
		// 咨询锁之外的兜底, 正常不会走到
		if db.IsUniqueViolation(err) {
			return nil, fault.Conflict(DuplicateRequest)
		}
		return nil, err
	}

	// 扣价格和发商品是两次变动, 先按统一的顺序锁齐, 否则与同时进行的出售互相等待而死锁
	if err := reward.Lock(tx, userID, order.Price, order.Goods); err != nil {
		return nil, err
	}
	bizID := strconv.FormatUint(order.ID, 10)
	paid, _, err := reward.Apply(tx, &reward.ApplyRequest{
		UserID:         userID,
		Bundle:         order.Price.Negate(),
		BizType:        BizBuy,
		BizID:          bizID,
		IdempotencyKey: "shop:" + bizID + ":pay",
		Remark:         order.Name,
	})
	if err != nil {
		return nil, err
	}
	granted, _, err := reward.Apply(tx, &reward.ApplyRequest{
		UserID:         userID,
		Bundle:         order.Goods,
		BizType:        BizGrant,
		BizID:          bizID,
		IdempotencyKey: "shop:" + bizID + ":grant",
		Remark:         order.Name,
	})
	if err != nil {
		return nil, err
	}
	if err := stats.Add(tx, userID, []string{stats.ScopeAll}, now, stats.Values{Metric(it.Code): req.Quantity}); err != nil {
		return nil, err
	}

	// 不限库存时 stock 为 NULL, 减去后仍为 NULL; 不改 updated_at, 让 updated_at 仅反映后台配置变更
	if err := deductItemStock(tx, &it, req.Quantity, now); err != nil {
		return nil, err
	}
	return []*reward.Result{paid, granted}, nil
}

// deductItemStock 在事务末尾原子扣减库存并累加销量, 同时校验商品未被删除、仍在架且后台配置未并发修改
func deductItemStock(tx *gorm.DB, snapshot *Item, quantity int64, now time.Time) error {
	result := tx.Exec(
		`UPDATE shop_items
		SET sold = sold + ?, stock = stock - ?
		WHERE id = ?
			AND deleted_at IS NULL
			AND is_enabled
			AND (starts_at IS NULL OR starts_at <= ?)
			AND (ends_at IS NULL OR ends_at > ?)
			AND (stock IS NULL OR stock >= ?)
			AND updated_at = ?`,
		quantity, quantity, snapshot.ID, now, now, quantity, snapshot.UpdatedAt,
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	return resolvePurchaseConflict(tx, snapshot.ID, quantity, now)
}

// resolvePurchaseConflict 在原子扣库存未命中时重读最新商品状态, 区分已删除、已下架、库存不足与并发改价
func resolvePurchaseConflict(tx *gorm.DB, itemID uint64, quantity int64, now time.Time) error {
	var current Item
	if err := tx.Where("id = ?", itemID).Limit(1).Find(&current).Error; err != nil {
		return err
	}
	return classifyPurchaseConflict(&current, quantity, now)
}

// classifyPurchaseConflict 根据商品最新状态归类购买冲突对应的业务错误
func classifyPurchaseConflict(current *Item, quantity int64, now time.Time) error {
	if current == nil || current.ID == 0 {
		return fault.NotFound(ItemNotFound)
	}
	if !current.OnShelf(now) {
		return fault.Forbidden(OffShelf)
	}
	if current.Stock != nil && *current.Stock < quantity {
		return fault.Forbidden(SoldOut)
	}
	return fault.Conflict(PriceChanged)
}

// scale 把一份的价格或商品乘以份数; 单行不超过单笔上限, 乘以份数不会溢出, 超出上限时由 reward.Apply 拒绝
func scale(b reward.Bundle, quantity int64) reward.Bundle {
	var scaled reward.Bundle
	for _, line := range b.Currencies {
		scaled.Currencies = append(scaled.Currencies, reward.CurrencyLine{Currency: line.Currency, Amount: line.Amount * quantity})
	}
	for _, line := range b.Items {
		scaled.Items = append(scaled.Items, reward.ItemLine{ItemID: line.ItemID, Quantity: line.Quantity * quantity})
	}
	return scaled
}
