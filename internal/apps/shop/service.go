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
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// shopItemsCache 已启用商品静态定义的快照缓存, 仅用于列表浏览; 购买和退款始终直连数据库并叠加实时库存
var shopItemsCache = cache.New[[]Item](cache.NamespaceShopItems, cache.DefaultConfigTTL)

// loadEnabledShopItems 从缓存或数据库加载全部已启用商品定义
func loadEnabledShopItems(tx *gorm.DB) ([]Item, error) {
	return shopItemsCache.Get(db.TxContext(tx), func(loadCtx context.Context) ([]Item, error) {
		var items []Item
		if err := cache.LoaderDB(tx, loadCtx).Where("is_enabled").Order("sort_order, id").Find(&items).Error; err != nil {
			return nil, err
		}
		return items, nil
	})
}

// cloneShopItem 深拷贝商品中的引用字段与指针, 防止调用方修改缓存快照
func cloneShopItem(it Item) Item {
	it.Goods = it.Goods.Clone()
	it.Price = it.Price.Clone()
	it.OriginalPrice = it.OriginalPrice.Clone()
	it.Requirements = condition.Clone(it.Requirements)
	if it.Stock != nil {
		stock := *it.Stock
		it.Stock = &stock
	}
	if it.StartsAt != nil {
		t := *it.StartsAt
		it.StartsAt = &t
	}
	if it.EndsAt != nil {
		t := *it.EndsAt
		it.EndsAt = &t
	}
	return it
}

// overlayLiveStock 为设置了有限库存的商品从数据库回读实时剩余库存, 避免缓存展示旧库存
func overlayLiveStock(tx *gorm.DB, items []Item) error {
	var ids []uint64
	for i := range items {
		if items[i].Stock != nil {
			ids = append(ids, items[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	type stockRow struct {
		ID    uint64
		Stock *int64
	}
	var rows []stockRow
	if err := tx.Model(&Item{}).Select("id, stock").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	byID := make(map[uint64]*int64, len(rows))
	for _, row := range rows {
		byID[row.ID] = row.Stock
	}
	for i := range items {
		if items[i].Stock == nil {
			continue
		}
		if live, ok := byID[items[i].ID]; ok {
			items[i].Stock = live
		}
	}
	return nil
}

func init() {
	audit.RegisterAction(ActionShopItemCreate, "新建商品")
	audit.RegisterAction(ActionShopItemUpdate, "修改商品")
	audit.RegisterAction(ActionShopItemDelete, "删除商品")
	audit.RegisterAction(ActionShopOrderRefund, "订单退款")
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

// codePattern 商品代码, 小写字母、数字和下划线; 拼上前缀后不能超过 stats.metric 的长度
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// InvalidError 商品配置不合法, Error 返回的提示可以直接展示给管理员
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *InvalidError) Kind() fault.Kind { return fault.KindInvalid }

// RejectedError 不能购买, Error 返回的提示可以直接展示给玩家
type RejectedError struct {
	Reason string
}

func (e *RejectedError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *RejectedError) Kind() fault.Kind { return fault.KindForbidden }

// Metric 商品的限购计数指标, 如 shop_buy:potion; 范围为 stats.ScopeAll
func Metric(code string) string {
	return metricPrefix + code
}

// Validate 保存商品前校验配置, 校验后合并价格和商品中的同类项
//
// 配置不合法时返回 *InvalidError; 其他错误为查库失败等内部错误。名称等文本字段需要调用方先去掉首尾空白。
func Validate(tx *gorm.DB, it *Item) error {
	if !codePattern.MatchString(it.Code) {
		return &InvalidError{Reason: CodeInvalid}
	}
	if n := utf8.RuneCountInString(it.Name); n < 1 || n > 64 {
		return &InvalidError{Reason: NameInvalid}
	}
	if utf8.RuneCountInString(it.Tab) > maxTabLength {
		return &InvalidError{Reason: TabInvalid}
	}
	var err error
	if it.Goods, err = checkBundle(tx, it.Goods); err != nil {
		return err
	}
	if it.Goods.IsEmpty() {
		return &InvalidError{Reason: GoodsEmpty}
	}
	if it.Price, err = checkBundle(tx, it.Price); err != nil {
		return err
	}
	if it.OriginalPrice, err = checkBundle(tx, it.OriginalPrice); err != nil {
		return err
	}
	for _, limit := range []int64{it.Limits.Total, it.Limits.Daily, it.Limits.Season} {
		if limit < 0 || limit > maxLimit {
			return &InvalidError{Reason: LimitInvalid}
		}
	}
	if it.Stock != nil && (*it.Stock < 0 || *it.Stock > maxLimit) {
		return &InvalidError{Reason: LimitInvalid}
	}
	if it.StartsAt != nil && it.EndsAt != nil && !it.EndsAt.After(*it.StartsAt) {
		return &InvalidError{Reason: TimeInvalid}
	}
	if it.Requirements == nil {
		it.Requirements = []condition.Condition{}
	}
	if err := condition.Validate(tx, it.Requirements); err != nil {
		var conditionErr *condition.InvalidError
		if errors.As(err, &conditionErr) {
			return &InvalidError{Reason: fmt.Sprintf(RequirementInvalid, conditionErr.Error())}
		}
		return err
	}
	return nil
}

// bundleReasons reward.Check 的提示 -> 商城的说法, 没有列出的原样展示
var bundleReasons = map[string]string{
	reward.LinesTooMany:     LinesTooMany,
	reward.AmountInvalid:    AmountInvalid,
	reward.CurrencyNotFound: CurrencyNotFound,
	reward.ItemsNotFound:    ItemsNotFound,
}

// checkBundle 用 reward.Check 校验价格或商品, 提示换成商城的说法; 已停用的货币和已下架的物品可以保存, 购买时才拒绝
func checkBundle(tx *gorm.DB, b reward.Bundle) (reward.Bundle, error) {
	normalized, err := reward.Check(tx, b)
	var invalid *reward.InvalidError
	if errors.As(err, &invalid) {
		if reason, ok := bundleReasons[invalid.Reason]; ok {
			return reward.Bundle{}, &InvalidError{Reason: reason}
		}
		return reward.Bundle{}, &InvalidError{Reason: invalid.Reason}
	}
	return normalized, err
}

// PurchaseRequest 一次购买
type PurchaseRequest struct {
	Code           string
	Quantity       int64          // 份数, 1 到 MaxQuantity
	Price          *reward.Bundle // 玩家看到的一份的价格, 不为空时与当前价格不一致则拒绝
	IdempotencyKey string         // 同一用户内唯一, 重复提交返回原订单
}

// Purchase 购买商品, 返回订单; 同一个幂等键重复提交时返回原订单, replayed 为 true
//
// 一个事务内检查上架时间、库存、购买条件和限购, 扣价格、发商品、写订单、累加限购计数、扣库存, 任何一步失败整体回滚;
// 不能购买时返回 *RejectedError, 余额或物品不足时返回 wallet.InsufficientBalance 或 inventory.InsufficientQuantity。
func Purchase(ctx context.Context, userID uint64, req *PurchaseRequest) (*OrderView, bool, error) {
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
			if order.ItemCode != req.Code || order.Quantity != req.Quantity {
				return fault.Conflict(IdempotencyConflict)
			}
			replayed = true
			return nil
		}

		var err error
		results, err = purchase(tx, userID, req, &order)
		return err
	})
	switch reward.FailureOf(err) {
	case reward.Unavailable:
		return nil, false, &RejectedError{Reason: GoodsUnavailable}
	case reward.TooLarge:
		return nil, false, fault.Invalid(AmountTooLarge)
	}
	if err != nil {
		return nil, false, err
	}
	reward.PushResults(ctx, results...)
	views, err := newOrderViews(db.DB(ctx), []Order{order})
	if err != nil {
		return nil, false, err
	}
	return &views[0], replayed, nil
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
		return nil, &RejectedError{Reason: OffShelf}
	}
	if req.Price != nil {
		seen, err := req.Price.Normalize()
		if err != nil || !reflect.DeepEqual(seen, it.Price) {
			return nil, fault.Conflict(PriceChanged)
		}
	}
	if it.Stock != nil && *it.Stock < req.Quantity {
		return nil, &RejectedError{Reason: SoldOut}
	}
	unmet, err := condition.FirstUnmet(tx, userID, it.Requirements)
	if err != nil {
		return nil, err
	}
	if unmet != nil {
		return nil, &RejectedError{Reason: fmt.Sprintf(RequirementUnmet, unmet.Text)}
	}
	if err := checkLimits(tx, userID, &it, req.Quantity, now); err != nil {
		return nil, err
	}

	*order = Order{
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
		BizType:        wallet.BizShopBuy,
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
		BizType:        wallet.BizShopGrant,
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
		return &RejectedError{Reason: OffShelf}
	}
	if current.Stock != nil && *current.Stock < quantity {
		return &RejectedError{Reason: SoldOut}
	}
	return fault.Conflict(PriceChanged)
}

// limitPeriod 一种限购和计数所在的统计周期
type limitPeriod struct {
	Type   string // 见 LimitTotal 等
	Label  string // 展示给玩家的名称
	Limit  int64
	Period string // 统计周期, 赛季限购在没有进行中的赛季时为空
}

// limitPeriods 商品设置了的限购; current 为 at 时进行中的赛季, 可以为空
func limitPeriods(it *Item, at time.Time, current *season.Season) []limitPeriod {
	var periods []limitPeriod
	if it.Limits.Total > 0 {
		periods = append(periods, limitPeriod{Type: LimitTotal, Label: "每人", Limit: it.Limits.Total, Period: stats.PeriodTotal})
	}
	if it.Limits.Daily > 0 {
		periods = append(periods, limitPeriod{Type: LimitDaily, Label: "每天", Limit: it.Limits.Daily, Period: stats.PeriodDay(at)})
	}
	if it.Limits.Season > 0 {
		lp := limitPeriod{Type: LimitSeason, Label: "每赛季", Limit: it.Limits.Season}
		if current != nil {
			lp.Period = season.Period(current.Code)
		}
		periods = append(periods, lp)
	}
	return periods
}

// checkLimits 加上本次购买的份数后不能超过任何一种限购; 赛季限购需要有进行中的赛季
func checkLimits(tx *gorm.DB, userID uint64, it *Item, quantity int64, at time.Time) error {
	var current *season.Season
	if it.Limits.Season > 0 {
		var err error
		if current, err = season.Current(tx, at); err != nil {
			return err
		}
		if current == nil {
			return &RejectedError{Reason: SeasonRequired}
		}
	}
	periods := limitPeriods(it, at, current)
	if len(periods) == 0 {
		return nil
	}
	metric := Metric(it.Code)
	keys := make([]stats.StatKey, len(periods))
	for i, lp := range periods {
		keys[i] = stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric}
	}
	boughtMap, err := stats.GetBatch(tx, userID, keys)
	if err != nil {
		return err
	}
	for i, lp := range periods {
		bought := boughtMap[keys[i]]
		if bought+quantity > lp.Limit {
			return &RejectedError{Reason: fmt.Sprintf(LimitReached, lp.Label, lp.Limit, bought)}
		}
	}
	return nil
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
			BizType:        wallet.BizShopRefund,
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

// ItemView 玩家看到的商品
type ItemView struct {
	Code          string               `json:"code"`
	Name          string               `json:"name"`
	Description   string               `json:"description"`
	ImageURL      string               `json:"image_url"`
	Tab           string               `json:"tab"`
	Goods         []reward.Line        `json:"goods"`          // 一份商品
	Price         []reward.Line        `json:"price"`          // 一份的价格, 为空时免费
	OriginalPrice []reward.Line        `json:"original_price"` // 原价, 为空时不展示
	Requirements  []condition.Progress `json:"requirements"`   // 每个购买条件的达成情况
	Eligible      bool                 `json:"eligible"`       // 满足全部购买条件
	Limits        []LimitView          `json:"limits"`         // 设置了的限购和已购买的份数
	Stock         *int64               `json:"stock"`          // 全服剩余库存, 为空时不限
	EndsAt        *time.Time           `json:"ends_at"`        // 下架时间, 为空时不限
	MaxQuantity   int64                `json:"max_quantity"`   // 当前余额、支付物品、库存、限购及单次变动上限允许购买的最大份数
}

// LimitView 一种限购和用户已购买的份数
type LimitView struct {
	Type   string `json:"type"` // total、daily 或 season
	Limit  int64  `json:"limit"`
	Bought int64  `json:"bought"` // 赛季限购在没有进行中的赛季时为 0, 此时不能购买
}

// QueryItems 获取当前上架的商品, 按排序值和 ID 排列, 附带用户对购买条件的达成情况和已购买的份数
func QueryItems(ctx context.Context, userID uint64) ([]ItemView, error) {
	tx := db.DB(ctx)
	now := time.Now()
	all, err := loadEnabledShopItems(tx)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(all))
	for _, it := range all {
		if it.OnShelf(now) {
			items = append(items, cloneShopItem(it))
		}
	}
	views := make([]ItemView, len(items))
	if len(items) == 0 {
		return views, nil
	}
	if err := overlayLiveStock(tx, items); err != nil {
		return nil, err
	}

	bundles := make([]reward.Bundle, 0, len(items)*3)
	reqGroups := make([][]condition.Condition, len(items))
	for i, it := range items {
		bundles = append(bundles, it.Goods, it.Price, it.OriginalPrice)
		reqGroups[i] = it.Requirements
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	current, err := season.Current(tx, now)
	if err != nil {
		return nil, err
	}
	bought, err := queryBought(tx, userID, items, now, current)
	if err != nil {
		return nil, err
	}
	resources, err := queryPurchaseResources(tx, userID, items)
	if err != nil {
		return nil, err
	}
	evalTx, err := condition.Prepare(tx, userID, reqGroups...)
	if err != nil {
		return nil, err
	}

	for i := range items {
		it := &items[i]
		progress, err := condition.Evaluate(evalTx, userID, it.Requirements)
		if err != nil {
			return nil, err
		}
		eligible := true
		for _, p := range progress {
			eligible = eligible && p.Met
		}
		limits := []LimitView{}
		metric := Metric(it.Code)
		for _, lp := range limitPeriods(it, now, current) {
			limits = append(limits, LimitView{
				Type:   lp.Type,
				Limit:  lp.Limit,
				Bought: bought[stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric}],
			})
		}
		views[i] = ItemView{
			Code:          it.Code,
			Name:          it.Name,
			Description:   it.Description,
			ImageURL:      it.ImageURL,
			Tab:           it.Tab,
			Goods:         lines[i*3],
			Price:         lines[i*3+1],
			OriginalPrice: lines[i*3+2],
			Requirements:  progress,
			Eligible:      eligible,
			Limits:        limits,
			Stock:         it.Stock,
			EndsAt:        it.EndsAt,
		}
		views[i].MaxQuantity = resources.maxQuantity(it, &views[i], current != nil)
	}
	return views, nil
}

// queryBought 一次查出用户对设置了限购的商品在累计、at 当天和当前赛季已购买的份数
func queryBought(tx *gorm.DB, userID uint64, items []Item, at time.Time, current *season.Season) (map[stats.StatKey]int64, error) {
	keys := make([]stats.StatKey, 0, len(items))
	for i := range items {
		metric := Metric(items[i].Code)
		for _, lp := range limitPeriods(&items[i], at, current) {
			if lp.Period != "" {
				keys = append(keys, stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric})
			}
		}
	}
	return stats.GetBatch(tx, userID, keys)
}

// OrderView 玩家看到的订单, 价格和商品带名称
type OrderView struct {
	ID         uint64        `json:"id"`
	ItemCode   string        `json:"item_code"`
	Name       string        `json:"name"`
	Quantity   int64         `json:"quantity"`
	Price      []reward.Line `json:"price"` // 实际支付的总价
	Goods      []reward.Line `json:"goods"` // 实际得到的全部商品
	Status     string        `json:"status"`
	RefundedAt *time.Time    `json:"refunded_at"`
	CreatedAt  time.Time     `json:"created_at"`
}

// QueryUserOrders 分页获取用户的订单, 从新到旧
func QueryUserOrders(ctx context.Context, userID uint64, offset, limit int) (int64, []OrderView, error) {
	tx := db.DB(ctx)
	query := tx.Model(&Order{}).Where("user_id = ?", userID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}
	var orders []Order
	if err := query.Order("id DESC").Offset(offset).Limit(limit).Find(&orders).Error; err != nil {
		return 0, nil, err
	}
	views, err := newOrderViews(tx, orders)
	if err != nil {
		return 0, nil, err
	}
	return total, views, nil
}

// newOrderViews 订单带上价格和商品的名称
func newOrderViews(tx *gorm.DB, orders []Order) ([]OrderView, error) {
	bundles := make([]reward.Bundle, 0, len(orders)*2)
	for _, o := range orders {
		bundles = append(bundles, o.Price, o.Goods)
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	views := make([]OrderView, len(orders))
	for i, o := range orders {
		views[i] = OrderView{
			ID:         o.ID,
			ItemCode:   o.ItemCode,
			Name:       o.Name,
			Quantity:   o.Quantity,
			Price:      lines[i*2],
			Goods:      lines[i*2+1],
			Status:     o.Status,
			RefundedAt: o.RefundedAt,
			CreatedAt:  o.CreatedAt,
		}
	}
	return views, nil
}
