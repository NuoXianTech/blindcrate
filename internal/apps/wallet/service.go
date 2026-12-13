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

package wallet

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/ledger"
	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() {
	audit.RegisterAction(ActionWalletAdjust, "调整余额")
	audit.RegisterAction(ActionCurrencyCreate, "新建货币")
	audit.RegisterAction(ActionCurrencyUpdate, "修改货币")
	params.RegisterSource(SourceCurrency, params.Source{Options: currencyOptions, First: true})
	// 本模块和早期模块的业务类型, 新模块在自己的 init 中登记
	for _, t := range []ledger.BizType{
		{Code: BizAdminAdjust, Label: "管理员调整"},
		{Code: BizItemSell, Label: "出售物品"},
		{Code: BizItemSellFee, Label: "出售手续费"},
		{Code: BizItemUseRefund, Label: "道具折现退还"},
		{Code: BizSignupGrant, Label: "新手资金"},
		{Code: BizMatchEntryFee, Label: "对局入场费"},
		{Code: BizMatchCarryFreeze, Label: "冻结带入资金"},
		{Code: BizMatchCarryRelease, Label: "解冻带入资金"},
		{Code: BizMatchBidSettle, Label: "竞拍成交"},
		{Code: BizMatchRefund, Label: "对局退还"},
		{Code: BizMatchReward, Label: "竞拍所得"},
		{Code: BizMatchPoolShare, Label: "奖池分红"},
		{Code: BizShopBuy, Label: "商城购买"},
		{Code: BizShopGrant, Label: "商城获得"},
		{Code: BizShopRefund, Label: "商城退款"},
	} {
		ledger.RegisterBizType(ledger.KindWallet, t.Code, t.Label)
	}
}

// codePattern 货币代码, 小写字母、数字和下划线
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ChangeRequest 一次余额变动
//
// 常见用法:
//   - 入账: Amount = +x
//   - 出账: Amount = -x
//   - 冻结(如竞拍押金): Amount = -x, FrozenAmount = +x
//   - 解冻(如流拍退回): Amount = +x, FrozenAmount = -x
//   - 扣除冻结(如成交): FrozenAmount = -x
type ChangeRequest struct {
	UserID         uint64
	Currency       string
	Amount         int64  // 可用余额变动, 正数入账, 负数出账
	FrozenAmount   int64  // 冻结余额变动, 正数冻结, 负数解冻或扣除
	BizType        string // 业务类型, 见 constants.go, 最长 32
	BizID          string // 业务单号, 便于按业务回查流水, 最长 64
	IdempotencyKey string // 非空时同一个 key 只生效一次, 需带业务前缀保证全局唯一, 最长 128
	OperatorID     uint64 // 操作人, 0 表示系统
	Remark         string // 最长 255 个字符
}

// Change 变动余额并写一条流水, 所有余额变动都必须走这里
//
// tx 必须是调用方开启的事务, 余额变动与业务写入一起提交或回滚;
// 返回错误时调用方应回滚整个事务。
//
// 幂等键命中已有流水时不重复变动, 返回已有流水且 replayed 为 true;
// 同一个幂等键但变动内容不同时返回 IdempotencyConflict。
func Change(tx *gorm.DB, req *ChangeRequest) (*Transaction, bool, error) {
	if committer, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok || committer == nil {
		return nil, false, errors.New("wallet: Change must run inside a transaction")
	}
	if err := validateChange(req); err != nil {
		return nil, false, err
	}

	// 幂等: 同一个 key 的并发请求在咨询锁上排队, 后到的能看到先到的已提交流水
	if req.IdempotencyKey != "" {
		if err := db.Lock(tx, "wallet:"+req.IdempotencyKey); err != nil {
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

	if err := checkCurrency(tx, req.Currency); err != nil {
		return nil, false, err
	}
	balance, err := applyBalance(tx, req)
	if err != nil {
		return nil, false, err
	}

	txn := &Transaction{
		UserID:         req.UserID,
		Currency:       req.Currency,
		Amount:         req.Amount,
		FrozenAmount:   req.FrozenAmount,
		BalanceAfter:   balance.Balance,
		FrozenAfter:    balance.Frozen,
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
	if req.UserID == 0 || req.Currency == "" || req.BizType == "" {
		return errors.New("wallet: user_id, currency and biz_type are required")
	}
	if len(req.BizType) > 32 || len(req.BizID) > 64 || len(req.IdempotencyKey) > 128 || utf8.RuneCountInString(req.Remark) > 255 {
		return errors.New("wallet: biz_type, biz_id, idempotency_key or remark too long")
	}
	if !ledger.Registered(ledger.KindWallet, req.BizType) {
		return errors.New("wallet: biz_type " + req.BizType + " not registered")
	}
	if req.Amount == 0 && req.FrozenAmount == 0 {
		return fault.Invalid(AmountInvalid)
	}
	if !amountInRange(req.Amount) || !amountInRange(req.FrozenAmount) {
		return fault.Invalid(AmountInvalid)
	}
	return nil
}

// amountInRange 单笔变动不能超过 MaxAmount
func amountInRange(amount int64) bool {
	return amount >= -MaxAmount && amount <= MaxAmount
}

// currencyOptions 可以选的货币: 全部启用的货币, 按排序值排列
//
// 对货币加共享锁, 保存设置时货币不会被并发停用, 见 CheckDisable。
func currencyOptions(tx *gorm.DB) ([]params.Option, error) {
	var currencies []Currency
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("is_enabled").Order("sort_order, code").Find(&currencies).Error; err != nil {
		return nil, err
	}
	options := make([]params.Option, len(currencies))
	for i, currency := range currencies {
		options[i] = params.Option{Value: currency.Code, Label: currency.Name, Hint: currency.Code}
	}
	return options, nil
}

// ValidateCurrency 校验货币的代码和名称
func ValidateCurrency(c *Currency) error {
	if !codePattern.MatchString(c.Code) {
		return fault.Invalid(CurrencyCodeInvalid)
	}
	if n := utf8.RuneCountInString(c.Name); n < 1 || n > 32 {
		return fault.Invalid(CurrencyNameInvalid)
	}
	return nil
}

// CheckDisable 基础货币不能停用, 是基础货币时返回 CurrencyIsBase
//
// 调用方需先锁定货币; 保存设置时对可选的货币加了共享锁, 两边不会同时生效。
func CheckDisable(tx *gorm.DB, code string) error {
	economy, err := settings.Economy.Get(tx.Statement.Context)
	if err != nil {
		return err
	}
	if economy.BaseCurrency == code {
		return fault.Conflict(CurrencyIsBase)
	}
	return nil
}

type currenciesSnapshot struct {
	list   []Currency
	byCode map[string]Currency
}

var currenciesCache = cache.New[*currenciesSnapshot](cache.NamespaceCurrencies, cache.DefaultConfigTTL)

func loadCurrenciesSnapshot(tx *gorm.DB) (*currenciesSnapshot, error) {
	return currenciesCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*currenciesSnapshot, error) {
		rows := []Currency{}
		if err := cache.LoaderDB(tx, loadCtx).Order("sort_order, code").Find(&rows).Error; err != nil {
			return nil, err
		}
		byCode := make(map[string]Currency, len(rows))
		for _, c := range rows {
			byCode[c.Code] = c
		}
		return &currenciesSnapshot{list: rows, byCode: byCode}, nil
	})
}

// CachedCurrency 按代码从进程内缓存读取货币定义, 事务绕过上下文下自动回退查库
func CachedCurrency(tx *gorm.DB, code string) (Currency, bool, error) {
	snap, err := loadCurrenciesSnapshot(tx)
	if err != nil {
		return Currency{}, false, err
	}
	c, ok := snap.byCode[code]
	return c, ok, nil
}

// CachedCurrencyMap 从进程内缓存读取全部货币定义映射副本, 消除跨模块重复全表扫描 currencies
func CachedCurrencyMap(tx *gorm.DB) (map[string]Currency, error) {
	snap, err := loadCurrenciesSnapshot(tx)
	if err != nil {
		return nil, err
	}
	return maps.Clone(snap.byCode), nil
}

// checkCurrency 货币必须存在且启用
func checkCurrency(tx *gorm.DB, code string) error {
	currency, ok, err := CachedCurrency(tx, code)
	if err != nil {
		return err
	}
	if !ok {
		return fault.Invalid(CurrencyNotFound)
	}
	if !currency.IsEnabled {
		return fault.Invalid(CurrencyDisabled)
	}
	return nil
}

// LockBalances 按货币代码的顺序锁定用户的这些余额, 直到事务结束; 还没有余额的货币没有行可锁
//
// 一个事务要分几次变动同一用户的物品和余额时先调用, 见 reward.Lock。
func LockBalances(tx *gorm.DB, userID uint64, currencies []string) error {
	if len(currencies) == 0 {
		return nil
	}
	var locked []string
	return tx.Model(&Balance{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND currency IN ?", userID, currencies).Order("currency").Pluck("currency", &locked).Error
}

// applyBalance 原子地变动余额并返回变动后的余额行
//
// 不先查后改, 而是把"余额够不够"写进 UPDATE 的条件里,
// 并发请求会在行锁上排队, 余额不足时不命中任何行。
func applyBalance(tx *gorm.DB, req *ChangeRequest) (*Balance, error) {
	var balance Balance
	var result *gorm.DB
	if req.Amount >= 0 && req.FrozenAmount >= 0 {
		// 只增不减: 余额行不存在时直接创建
		result = tx.Raw(
			`INSERT INTO wallet_balances (user_id, currency, balance, frozen) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, currency) DO UPDATE SET
				balance = wallet_balances.balance + EXCLUDED.balance,
				frozen = wallet_balances.frozen + EXCLUDED.frozen,
				updated_at = NOW()
			RETURNING *`,
			req.UserID, req.Currency, req.Amount, req.FrozenAmount,
		).Scan(&balance)
	} else {
		result = tx.Raw(
			`UPDATE wallet_balances SET balance = balance + ?, frozen = frozen + ?, updated_at = NOW()
			WHERE user_id = ? AND currency = ? AND balance + ? >= 0 AND frozen + ? >= 0
			RETURNING *`,
			req.Amount, req.FrozenAmount, req.UserID, req.Currency, req.Amount, req.FrozenAmount,
		).Scan(&balance)
	}
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		// 没命中时回查一次, 区分是可用余额还是冻结余额不够; 余额行不存在按 0 处理
		var current Balance
		if err := tx.Where("user_id = ? AND currency = ?", req.UserID, req.Currency).Limit(1).Find(&current).Error; err != nil {
			return nil, err
		}
		if current.Balance+req.Amount < 0 {
			return nil, fault.Forbidden(InsufficientBalance)
		}
		return nil, fault.Forbidden(InsufficientFrozen)
	}
	return &balance, nil
}

// sameChange 幂等键重放时校验变动内容一致
func (t *Transaction) sameChange(req *ChangeRequest) bool {
	return t.UserID == req.UserID &&
		t.Currency == req.Currency &&
		t.Amount == req.Amount &&
		t.FrozenAmount == req.FrozenAmount &&
		t.BizType == req.BizType &&
		t.BizID == req.BizID &&
		t.Remark == req.Remark
}

// BalanceItem 用户某种货币的余额, 带上货币信息方便展示
type BalanceItem struct {
	Currency  string `json:"currency"`
	Name      string `json:"name"`
	Decimals  int16  `json:"decimals"`
	IsEnabled bool   `json:"is_enabled"`
	Balance   int64  `json:"balance"`
	Frozen    int64  `json:"frozen"`
}

// QueryBalances 查询用户各货币余额, 没有余额行的货币按 0 返回
//
// includeDisabled 为 false 时隐藏已停用且没有余额的货币。
func QueryBalances(ctx context.Context, userID uint64, includeDisabled bool) ([]BalanceItem, error) {
	query := db.DB(ctx).Model(&Currency{}).
		Select(
			"currencies.code AS currency, currencies.name, currencies.decimals, currencies.is_enabled, "+
				"COALESCE(wallet_balances.balance, 0) AS balance, COALESCE(wallet_balances.frozen, 0) AS frozen",
		).
		Joins("LEFT JOIN wallet_balances ON wallet_balances.currency = currencies.code AND wallet_balances.user_id = ?", userID)
	if !includeDisabled {
		query = query.Where("currencies.is_enabled OR wallet_balances.balance > 0 OR wallet_balances.frozen > 0")
	}

	items := []BalanceItem{}
	if err := query.Order("currencies.sort_order, currencies.code").Scan(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// QueryCurrencies 获取全部货币定义
func QueryCurrencies(ctx context.Context) ([]Currency, error) {
	snap, err := loadCurrenciesSnapshot(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	return slices.Clone(snap.list), nil
}

// TransactionItem 用户自己看到的流水, 不含操作人和幂等键
type TransactionItem struct {
	ID           uint64    `json:"id"`
	Currency     string    `json:"currency"`
	Amount       int64     `json:"amount"`
	FrozenAmount int64     `json:"frozen_amount"`
	BalanceAfter int64     `json:"balance_after"`
	FrozenAfter  int64     `json:"frozen_after"`
	BizType      string    `json:"biz_type"`
	BizID        string    `json:"biz_id"`
	Remark       string    `json:"remark"`
	CreatedAt    time.Time `json:"created_at"`
}

// QueryUserTransactions 获取用户自己的流水
func QueryUserTransactions(ctx context.Context, userID uint64, req *ListTransactionsRequest) (int64, []TransactionItem, error) {
	offset := (req.Current - 1) * req.Size

	query := db.DB(ctx).Model(&Transaction{}).Where("user_id = ?", userID)
	if req.Currency != "" {
		query = query.Where("currency = ?", req.Currency)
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

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	items := []TransactionItem{}
	if err := query.Order("id DESC").Offset(offset).Limit(req.Size).Scan(&items).Error; err != nil {
		return 0, nil, err
	}
	return total, items, nil
}
