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
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/ledger"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() {
	audit.RegisterAction(ActionInventoryAdjust, "调整背包")
	// 本模块和早期模块的业务类型, 新模块在自己的 init 中登记
	for _, t := range []ledger.BizType{
		{Code: BizAdminAdjust, Label: "管理员调整"},
		{Code: BizItemSell, Label: "出售物品"},
		{Code: BizItemUse, Label: "使用道具"},
		{Code: BizItemUseRefund, Label: "退还道具"},
		{Code: BizMatchEntryFee, Label: "对局入场费"},
		{Code: BizMatchRefund, Label: "对局退还"},
		{Code: BizMatchReward, Label: "竞拍所得"},
		{Code: BizShopBuy, Label: "商城购买"},
		{Code: BizShopGrant, Label: "商城获得"},
		{Code: BizShopRefund, Label: "商城退款"},
	} {
		ledger.RegisterBizType(ledger.KindInventory, t.Code, t.Label)
	}
}

// ChangeRequest 一次背包变动
type ChangeRequest struct {
	UserID         uint64
	ItemID         uint64
	Quantity       int64  // 正数获得, 负数消耗
	BizType        string // 业务类型, 见 constants.go, 最长 32
	BizID          string // 业务单号, 便于按业务回查流水, 最长 64
	BatchID        uint64 // 同一次变动多种物品时, 第二种起传第一种的流水 ID, 见 Transaction.BatchID
	IdempotencyKey string // 非空时同一个 key 只生效一次, 需带业务前缀保证全局唯一, 最长 128
	OperatorID     uint64 // 操作人, 0 表示系统
	Remark         string // 最长 255 个字符
}

// Change 变动背包并写一条流水, 所有背包变动都必须走这里
//
// tx 必须是调用方开启的事务, 背包变动与业务写入一起提交或回滚;
// 返回错误时调用方应回滚整个事务。
//
// 获得物品要求物品已上架, 消耗不受上架状态限制。
// 幂等键命中已有流水时不重复变动, 返回已有流水且 replayed 为 true;
// 同一个幂等键但变动内容不同时返回 IdempotencyConflict。
func Change(tx *gorm.DB, req *ChangeRequest) (*Transaction, bool, error) {
	if committer, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok || committer == nil {
		return nil, false, errors.New("inventory: Change must run inside a transaction")
	}
	if err := validateChange(req); err != nil {
		return nil, false, err
	}

	// 幂等: 同一个 key 的并发请求在咨询锁上排队, 后到的能看到先到的已提交流水
	if req.IdempotencyKey != "" {
		if err := db.Lock(tx, "inventory:"+req.IdempotencyKey); err != nil {
			return nil, false, err
		}
		// 查不到是常态, 用 Find 避免每次都打 record not found 日志
		var existing Transaction
		if err := tx.Where("idempotency_key = ?", req.IdempotencyKey).Limit(1).Find(&existing).Error; err != nil {
			return nil, false, err
		}
		if existing.ID != 0 {
			if !existing.sameChange(req) {
				return nil, false, fault.Conflict(IdempotencyConflict)
			}
			return &existing, true, nil
		}
	}

	target, err := checkItem(tx, req)
	if err != nil {
		return nil, false, err
	}
	userItem, err := applyQuantity(tx, req)
	if err != nil {
		return nil, false, err
	}

	txn := &Transaction{
		BatchID:        req.BatchID,
		UserID:         req.UserID,
		ItemID:         req.ItemID,
		ItemName:       target.Name,
		Quantity:       req.Quantity,
		QuantityAfter:  userItem.Quantity,
		BizType:        req.BizType,
		BizID:          req.BizID,
		IdempotencyKey: req.IdempotencyKey,
		OperatorID:     req.OperatorID,
		Remark:         req.Remark,
	}
	if err := tx.Create(txn).Error; err != nil {
		// 咨询锁之外的兜底, 正常不会走到
		if db.IsUniqueViolation(err) {
			return nil, false, fault.Conflict(DuplicateRequest)
		}
		return nil, false, err
	}
	return txn, false, nil
}

// validateChange 校验变动内容, 字段超长属于调用方的编程错误
func validateChange(req *ChangeRequest) error {
	if req.UserID == 0 || req.ItemID == 0 || req.BizType == "" {
		return errors.New("inventory: user_id, item_id and biz_type are required")
	}
	if len(req.BizType) > 32 || len(req.BizID) > 64 || len(req.IdempotencyKey) > 128 || utf8.RuneCountInString(req.Remark) > 255 {
		return errors.New("inventory: biz_type, biz_id, idempotency_key or remark too long")
	}
	if !ledger.Registered(ledger.KindInventory, req.BizType) {
		return errors.New("inventory: biz_type " + req.BizType + " not registered")
	}
	if req.Quantity == 0 || req.Quantity < -MaxQuantity || req.Quantity > MaxQuantity {
		return fault.Invalid(QuantityInvalid)
	}
	return nil
}

// checkItem 获得时物品必须存在且已上架; 消耗时已删除的物品按占位物品处理, 流水记录占位名称
//
// 获得时以共享锁读物品, 与删除、修改的行锁互斥, 避免刚被删除或下架的物品仍被发放。
func checkItem(tx *gorm.DB, req *ChangeRequest) (*item.Item, error) {
	if req.Quantity < 0 {
		items, err := item.Resolve(tx, []uint64{req.ItemID})
		if err != nil {
			return nil, err
		}
		return items[req.ItemID], nil
	}

	var target item.Item
	if err := target.Exact(tx.Clauses(clause.Locking{Strength: "SHARE"}), req.ItemID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fault.Invalid(item.ItemNotFound)
		}
		return nil, err
	}
	if !target.IsEnabled {
		return nil, fault.Invalid(item.ItemDisabled)
	}
	return &target, nil
}

// LockItems 按物品 ID 的顺序锁定用户背包中的这些物品, 直到事务结束; 还没有的物品没有行可锁
//
// 一个事务要分几次变动同一用户的物品和余额时先调用, 见 reward.Lock。
func LockItems(tx *gorm.DB, userID uint64, itemIDs []uint64) error {
	if len(itemIDs) == 0 {
		return nil
	}
	var locked []uint64
	return tx.Model(&UserItem{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND item_id IN ?", userID, itemIDs).Order("item_id").Pluck("item_id", &locked).Error
}

// applyQuantity 原子地变动数量并返回变动后的背包行
//
// 不先查后改, 而是把"数量够不够"写进 UPDATE 的条件里,
// 并发请求会在行锁上排队, 数量不足时不命中任何行。
func applyQuantity(tx *gorm.DB, req *ChangeRequest) (*UserItem, error) {
	var userItem UserItem
	var result *gorm.DB
	if req.Quantity > 0 {
		// 获得: 背包行不存在时直接创建
		result = tx.Raw(
			`INSERT INTO inventory_items (user_id, item_id, quantity) VALUES (?, ?, ?)
			ON CONFLICT (user_id, item_id) DO UPDATE SET
				quantity = inventory_items.quantity + EXCLUDED.quantity,
				updated_at = NOW()
			RETURNING *`,
			req.UserID, req.ItemID, req.Quantity,
		).Scan(&userItem)
	} else {
		result = tx.Raw(
			`UPDATE inventory_items SET quantity = quantity + ?, updated_at = NOW()
			WHERE user_id = ? AND item_id = ? AND quantity + ? >= 0
			RETURNING *`,
			req.Quantity, req.UserID, req.ItemID, req.Quantity,
		).Scan(&userItem)
	}
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, fault.Forbidden(InsufficientQuantity)
	}
	return &userItem, nil
}

// sameChange 幂等键重放时校验变动内容一致
func (t *Transaction) sameChange(req *ChangeRequest) bool {
	return t.UserID == req.UserID &&
		t.ItemID == req.ItemID &&
		t.Quantity == req.Quantity &&
		t.BizType == req.BizType &&
		t.BizID == req.BizID &&
		t.Remark == req.Remark
}

// usableEffects 可以在背包中直接使用的效果代码, 只在启动前写入
var usableEffects = map[string]bool{}

// MarkUsable 登记一种可以在背包中直接使用的效果, 由 effect 模块在注册背包场景的效果时调用, 需要在启动前调用
func MarkUsable(effectCode string) {
	usableEffects[effectCode] = true
}

// UserItemDetail 背包中的一种物品, 附带物品信息
type UserItemDetail struct {
	ItemID        uint64    `json:"item_id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Quality       int16     `json:"quality"`
	Category      string    `json:"category"` // 类别代码, 见 item.RegisterCategory
	ImageURL      string    `json:"image_url"`
	SellCurrency  string    `json:"sell_currency"`
	SellPrice     int64     `json:"sell_price"`
	Width         int16     `json:"width"`
	Height        int16     `json:"height"`
	Effect        string    `json:"effect"` // 使用效果代码, 空表示不能使用, 见 effect 模块; 已删除的物品为空
	Usable        bool      `json:"usable"` // 可以在背包中直接使用, 见 MarkUsable
	IsEnabled     bool      `json:"is_enabled"`
	IsPlaceholder bool      `json:"is_placeholder"` // 物品已被删除, 按占位物品展示
	Quantity      int64     `json:"quantity"`
	CreatedAt     time.Time `json:"created_at"` // 首次获得时间
	UpdatedAt     time.Time `json:"updated_at"`
}

// QueryUserItems 获取用户背包中数量大于 0 的物品, 按品质从高到低排序
//
// 已删除的物品按占位物品返回; 占位物品没有品质, 排在最后, 按品质筛选时不会出现。
func QueryUserItems(ctx context.Context, userID uint64, req *ListItemsRequest) (int64, []UserItemDetail, error) {
	offset := (req.Current - 1) * req.Size

	quality := fmt.Sprintf("COALESCE(items.quality, %d)", item.PlaceholderQuality)
	query := db.DB(ctx).Model(&UserItem{}).
		Joins("LEFT JOIN items ON items.id = inventory_items.item_id AND items.deleted_at IS NULL").
		Where("inventory_items.user_id = ? AND inventory_items.quantity > 0", userID)
	if len(req.ItemIDs) > 0 {
		query = query.Where("inventory_items.item_id IN ?", req.ItemIDs)
	}
	if req.Quality != nil {
		query = query.Where(quality+" = ?", *req.Quality)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	var rows []UserItem
	if err := query.Select("inventory_items.*").
		Order(quality + " DESC, inventory_items.item_id").Offset(offset).Limit(req.Size).
		Find(&rows).Error; err != nil {
		return 0, nil, err
	}
	ids := make([]uint64, len(rows))
	for i := range rows {
		ids[i] = rows[i].ItemID
	}
	items, err := item.Resolve(db.DB(ctx), ids)
	if err != nil {
		return 0, nil, err
	}

	details := make([]UserItemDetail, len(rows))
	for i, row := range rows {
		target := items[row.ItemID]
		details[i] = UserItemDetail{
			ItemID:        row.ItemID,
			Name:          target.Name,
			Description:   target.Description,
			Quality:       target.Quality,
			Category:      target.Category,
			ImageURL:      target.ImageURL,
			SellCurrency:  target.SellCurrency,
			SellPrice:     target.SellPrice,
			Width:         target.Width,
			Height:        target.Height,
			Effect:        target.Effect,
			Usable:        usableEffects[target.Effect],
			IsEnabled:     target.IsEnabled,
			IsPlaceholder: target.IsPlaceholder,
			Quantity:      row.Quantity,
			CreatedAt:     row.CreatedAt,
			UpdatedAt:     row.UpdatedAt,
		}
	}
	return total, details, nil
}

// Record 用户自己看到的一条背包记录, 同一次变动的多种物品合并为一条, 不含操作人和幂等键
type Record struct {
	ID        uint64       `json:"id"` // 这次变动第一行流水的 ID
	BizType   string       `json:"biz_type"`
	BizID     string       `json:"biz_id"`
	Remark    string       `json:"remark"`
	CreatedAt time.Time    `json:"created_at"`
	Items     []RecordLine `json:"items"` // 每种物品一行, 按流水 ID 排序
}

// RecordLine 背包记录中一种物品的变动
type RecordLine struct {
	ItemID        uint64 `json:"item_id"`
	ItemName      string `json:"item_name"` // 变动时的物品名称
	Quantity      int64  `json:"quantity"`  // 正数获得, 负数消耗
	QuantityAfter int64  `json:"quantity_after"`
}

// batchKey 流水所属的批次, 即这次变动第一行流水的 ID, 与 Transaction.batch 一致
const batchKey = "CASE WHEN batch_id = 0 THEN id ELSE batch_id END"

// batch 流水所属的批次, 即这次变动第一行流水的 ID
func (t *Transaction) batch() uint64 {
	if t.BatchID == 0 {
		return t.ID
	}
	return t.BatchID
}

// canQueryBatchRoots 判断背包记录查询是否可以直接按根行 (batch_id = 0) 计数和分页
//
// 同批次流水共享 user_id 和 biz_type, 但明细物品和逐条 autoCreateTime 可能不同,
// 因此仅在未按物品或时间筛选时走根行快路径。
func canQueryBatchRoots(req *ListTransactionsRequest) bool {
	return req.ItemID == nil && req.StartTime == nil && req.EndTime == nil
}

// batchPageRow 带窗口总数的批次分页扫描结构
type batchPageRow struct {
	Batch      uint64
	TotalCount int64
}

// extractBatchPage 从带窗口总数的批次分页结果中拆出总数与批次 ID 列表
func extractBatchPage(page []batchPageRow) (int64, []uint64) {
	if len(page) == 0 {
		return 0, nil
	}
	batches := make([]uint64, len(page))
	for i, row := range page {
		batches[i] = row.Batch
	}
	return page[0].TotalCount, batches
}

// queryUserRecordBatches 分页获取用户的背包记录批次 ID 和总批次数
//
// 无物品/时间筛选时直查根行(batch_id = 0)命中部分索引, 有筛选时按批次表达式分组; 两条路径均用窗口函数一次扫描返回总数。
func queryUserRecordBatches(filtered func() *gorm.DB, req *ListTransactionsRequest) (int64, []uint64, error) {
	offset := (req.Current - 1) * req.Size
	roots := canQueryBatchRoots(req)

	var page []batchPageRow
	var err error
	if roots {
		err = filtered().Where("batch_id = 0").
			Select("id AS batch, COUNT(*) OVER() AS total_count").
			Order("id DESC").Offset(offset).Limit(req.Size).
			Scan(&page).Error
	} else {
		err = filtered().
			Select(batchKey + " AS batch, COUNT(*) OVER() AS total_count").
			Group(batchKey).Order("batch DESC").
			Offset(offset).Limit(req.Size).
			Scan(&page).Error
	}
	if err != nil {
		return 0, nil, err
	}
	if len(page) > 0 {
		total, batches := extractBatchPage(page)
		return total, batches, nil
	}
	if offset == 0 {
		return 0, nil, nil
	}

	// 页码越界时窗口查询返回空行, 仅在此兜底补查一次总数
	var total int64
	if roots {
		err = filtered().Where("batch_id = 0").Count(&total).Error
	} else {
		err = filtered().Select("COUNT(DISTINCT " + batchKey + ")").Scan(&total).Error
	}
	if err != nil {
		return 0, nil, err
	}
	return total, nil, nil
}

// QueryUserRecords 获取用户自己的背包记录, 同一次变动的多种物品合并为一条, 按时间倒序
//
// 先按批次分页, 再取出这一页各批次的流水; 按物品筛选时每条记录只含这种物品。
func QueryUserRecords(ctx context.Context, userID uint64, req *ListTransactionsRequest) (int64, []Record, error) {
	tx := db.DB(ctx)
	filtered := func() *gorm.DB {
		query := tx.Model(&Transaction{}).Where("user_id = ?", userID)
		if req.ItemID != nil {
			query = query.Where("item_id = ?", *req.ItemID)
		}
		if req.BizType != "" {
			query = query.Where("biz_type = ?", req.BizType)
		}
		if req.StartTime != nil {
			query = query.Where("created_at >= ?", *req.StartTime)
		}
		if req.EndTime != nil {
			query = query.Where("created_at < ?", *req.EndTime)
		}
		return query
	}

	total, batches, err := queryUserRecordBatches(filtered, req)
	if err != nil {
		return 0, nil, err
	}
	if len(batches) == 0 {
		return total, []Record{}, nil
	}

	var rows []Transaction
	if err := filtered().Where(batchKey+" IN ?", batches).Order("id").Find(&rows).Error; err != nil {
		return 0, nil, err
	}
	return total, groupRecords(batches, rows), nil
}

// groupRecords 把流水按批次合并成记录, 按 batches 的顺序返回
//
// rows 需按 ID 升序; 记录的时间、业务类型和备注取批次中最早的一行。
func groupRecords(batches []uint64, rows []Transaction) []Record {
	records := make([]Record, len(batches))
	index := make(map[uint64]int, len(batches))
	for i, batch := range batches {
		records[i] = Record{ID: batch, Items: []RecordLine{}}
		index[batch] = i
	}
	for _, row := range rows {
		i, ok := index[row.batch()]
		if !ok {
			continue
		}
		record := &records[i]
		if len(record.Items) == 0 {
			record.BizType, record.BizID, record.Remark, record.CreatedAt = row.BizType, row.BizID, row.Remark, row.CreatedAt
		}
		record.Items = append(record.Items, RecordLine{
			ItemID:        row.ItemID,
			ItemName:      row.ItemName,
			Quantity:      row.Quantity,
			QuantityAfter: row.QuantityAfter,
		})
	}
	return records
}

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
	economySettings, err := settings.Economy.Get(ctx)
	if err != nil {
		return nil, false, err
	}
	feeRate := int32(economySettings.SellFeeRate)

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
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 幂等: 同一个 key 的并发请求在咨询锁上排队, 后到的能看到先到的已提交出售单
		if err := db.Lock(tx, fmt.Sprintf("inventory_sell:%d:%s", userID, req.IdempotencyKey)); err != nil {
			return err
		}
		var existing SellOrder
		if err := tx.Where("user_id = ? AND idempotency_key = ?", userID, req.IdempotencyKey).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if existing.ID != 0 {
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
		if req.FeeRate != nil && *req.FeeRate != feeRate {
			return fault.Conflict(SellFeeRateChanged)
		}

		detail, itemTxns, walletTxns, err = sell(tx, userID, req.IdempotencyKey, feeRate, preferences.KeepOneCollectible, lines)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	PushChanges(ctx, itemTxns...)
	wallet.PushChanges(ctx, walletTxns...)
	return detail, replayed, nil
}

// sell 创建出售单, 扣除物品后按货币汇总入账, 再按手续费率扣除手续费, lines 需已按物品 ID 排序且不重复
//
// 返回出售单以及产生的背包流水和余额流水, 流水用于提交后推送。
func sell(tx *gorm.DB, userID uint64, idempotencyKey string, feeRate int32, keepOne bool, lines []SellItemsRequestItem) (*SellOrderDetail, []*Transaction, []*wallet.Transaction, error) {
	ids := make([]uint64, len(lines))
	for i := range lines {
		ids[i] = lines[i].ItemID
	}

	// 以共享锁读取当前售价, 与修改、删除物品的行锁互斥, 避免按刚被修改的价格成交
	items, err := item.Resolve(tx.Clauses(clause.Locking{Strength: "SHARE"}), ids)
	if err != nil {
		return nil, nil, nil, err
	}

	order := &SellOrder{UserID: userID, IdempotencyKey: idempotencyKey, FeeRate: feeRate, KeepOneCollectible: keepOne}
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
			BizType:  wallet.BizItemSell,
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
				BizType:  wallet.BizItemSellFee,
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
	if err := tx.Where("biz_type IN ? AND biz_id IN ?", []string{wallet.BizItemSell, wallet.BizItemSellFee}, bizIDs).Order("id").Find(&txns).Error; err != nil {
		return nil, err
	}
	for _, txn := range txns {
		orderID, _ := strconv.ParseUint(txn.BizID, 10, 64)
		detail := byID[orderID]
		if txn.BizType == wallet.BizItemSell {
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
