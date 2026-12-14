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

package walletadmin

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/admin"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 调账通知邮件
const (
	// SourceWalletAdjust 邮件来源: 管理员调整账户余额通知, 来源单号为流水 ID
	SourceWalletAdjust = "wallet_adjust"
	// walletAdjustMailTitle 余额变动通知邮件的标题
	walletAdjustMailTitle = "账户余额变动通知"
)

func init() {
	mailbox.RegisterSource(SourceWalletAdjust, "余额调整")
}

// WalletTransactionItem 管理后台展示的余额流水, 带上用户和操作人的用户名
type WalletTransactionItem struct {
	ID               uint64    `json:"id"`
	UserID           uint64    `json:"user_id"`
	Username         string    `json:"username"` // 用户已不存在时为空
	Currency         string    `json:"currency"`
	Amount           int64     `json:"amount"`
	FrozenAmount     int64     `json:"frozen_amount"`
	BalanceAfter     int64     `json:"balance_after"`
	FrozenAfter      int64     `json:"frozen_after"`
	BizType          string    `json:"biz_type"`
	BizID            string    `json:"biz_id"`
	IdempotencyKey   string    `json:"idempotency_key"`
	OperatorID       uint64    `json:"operator_id"`
	OperatorUsername string    `json:"operator_username"` // 系统操作或用户已不存在时为空
	Remark           string    `json:"remark"`
	CreatedAt        time.Time `json:"created_at"`
}

// QueryWalletTransactions 获取全部用户的余额流水
func QueryWalletTransactions(ctx context.Context, req *ListWalletTransactionsRequest) (int64, []WalletTransactionItem, error) {
	offset := (req.Current - 1) * req.Size

	query := db.DB(ctx).Model(&wallet.Transaction{})
	if req.UserID != nil {
		query = query.Where("wallet_transactions.user_id = ?", *req.UserID)
	}
	if req.OperatorID != nil {
		query = query.Where("wallet_transactions.operator_id = ?", *req.OperatorID)
	}
	if req.Currency != "" {
		query = query.Where("wallet_transactions.currency = ?", req.Currency)
	}
	if req.BizType != "" {
		query = query.Where("wallet_transactions.biz_type = ?", req.BizType)
	}
	if req.BizID != "" {
		query = query.Where("wallet_transactions.biz_id = ?", req.BizID)
	}
	if req.StartTime != nil {
		query = query.Where("wallet_transactions.created_at >= ?", *req.StartTime)
	}
	if req.EndTime != nil {
		query = query.Where("wallet_transactions.created_at < ?", *req.EndTime)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	items := []WalletTransactionItem{}
	if err := query.
		Select("wallet_transactions.*, COALESCE(users.username, '') AS username, COALESCE(operators.username, '') AS operator_username").
		Joins("LEFT JOIN users ON users.id = wallet_transactions.user_id").
		Joins("LEFT JOIN users AS operators ON operators.id = wallet_transactions.operator_id").
		Order("wallet_transactions.id DESC").Offset(offset).Limit(req.Size).
		Scan(&items).Error; err != nil {
		return 0, nil, err
	}

	return total, items, nil
}

// queryUserBalances 获取指定用户的各货币余额(含已停用货币)
func queryUserBalances(ctx context.Context, userID uint64) ([]wallet.BalanceItem, error) {
	var user auth.User
	if err := user.Exact(db.DB(ctx), userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fault.NotFound(auth.UserNotFound)
		}
		return nil, err
	}
	return wallet.QueryBalances(ctx, userID, true)
}

// doAdjustUserBalance 管理员给用户调账并发送余额变动通知邮件, 也可以给自己调账
//
// 幂等键由前端在每次打开调账表单时生成, 防止重复点击导致重复入账。
func doAdjustUserBalance(ctx context.Context, operatorID, userID uint64, req *AdjustUserBalanceRequest) (*wallet.Transaction, bool, error) {
	remark, err := admin.NormalizeRemark(req.Remark)
	if err != nil {
		return nil, false, err
	}

	var (
		txn      *wallet.Transaction
		replayed bool
		sent     *mailbox.Sent
	)
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		var user auth.User
		if err := user.Exact(tx, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound(auth.UserNotFound)
			}
			return err
		}

		var err error
		txn, replayed, err = wallet.Change(tx, &wallet.ChangeRequest{
			UserID:         userID,
			Currency:       req.Currency,
			Amount:         req.Amount,
			BizType:        wallet.BizAdminAdjust,
			IdempotencyKey: fmt.Sprintf("%s:%d:%s", wallet.BizAdminAdjust, operatorID, req.IdempotencyKey),
			OperatorID:     operatorID,
			Remark:         remark,
		})
		if err != nil || replayed {
			return err
		}

		currencies, err := wallet.CachedCurrencyMap(tx)
		if err != nil {
			return err
		}
		name, decimals := txn.Currency, int16(0)
		if c, ok := currencies[txn.Currency]; ok {
			name, decimals = c.Name, c.Decimals
		}
		sent, err = mailbox.Send(tx, []mailbox.Mail{{
			UserID:   userID,
			Source:   SourceWalletAdjust,
			SourceID: strconv.FormatUint(txn.ID, 10),
			Title:    walletAdjustMailTitle,
			Content:  walletAdjustMailContent(name, decimals, txn),
		}})
		return err
	})
	if err != nil {
		return nil, false, err
	}
	sent.Push(ctx)
	return txn, replayed, nil
}

// walletAdjustMailContent 构造后台调账通知邮件正文
func walletAdjustMailContent(name string, decimals int16, txn *wallet.Transaction) string {
	delta := wallet.FormatAmount(txn.Amount, decimals)
	if txn.Amount > 0 {
		delta = "+" + delta
	}
	var b strings.Builder
	fmt.Fprintf(&b, "管理员已调整你的「%s」余额: %s, 当前余额 %s。",
		name, delta, wallet.FormatAmount(txn.BalanceAfter, decimals))
	if txn.Remark != "" {
		fmt.Fprintf(&b, "备注: %s。", txn.Remark)
	}
	return b.String()
}

// doCreateCurrency 新建货币
func doCreateCurrency(ctx context.Context, req *CreateCurrencyRequest) (*wallet.Currency, error) {
	target := &wallet.Currency{Code: req.Code}
	ApplyCurrency(target, &req.CurrencyRequest)
	if err := wallet.ValidateCurrency(target); err != nil {
		return nil, err
	}
	if err := admin.Create(ctx, target, wallet.CurrencyTaken); err != nil {
		return nil, err
	}
	cache.Invalidate(ctx, cache.NamespaceCurrencies)
	return target, nil
}

// doUpdateCurrency 修改货币, 返回修改后的货币和本次修改的字段, 没有任何字段变化时不写库
func doUpdateCurrency(ctx context.Context, code string, req *CurrencyRequest) (*wallet.Currency, map[string]interface{}, error) {
	var (
		target  wallet.Currency
		changes map[string]interface{}
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := target.Exact(tx.Clauses(clause.Locking{Strength: "UPDATE"}), code); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound(wallet.CurrencyNotFound)
			}
			return err
		}
		old := target
		ApplyCurrency(&target, req)
		if err := CheckCurrencyChange(tx, &old, &target); err != nil {
			return err
		}
		changes = audit.Changes(currencyFields(&old), currencyFields(&target))
		if len(changes) == 0 {
			return nil
		}
		return tx.Save(&target).Error
	})
	if err != nil {
		return nil, nil, err
	}
	if len(changes) > 0 {
		cache.Invalidate(ctx, cache.NamespaceCurrencies)
	}
	return &target, changes, nil
}

// CheckCurrencyChange 校验修改后的货币
//
// 金额按最小单位存储, 小数位只影响展示; 货币已被使用时修改小数位会让现有金额整体变大或变小, 因此只能修改未使用的货币。
func CheckCurrencyChange(tx *gorm.DB, old, next *wallet.Currency) error {
	if err := wallet.ValidateCurrency(next); err != nil {
		return err
	}
	if next.Decimals != old.Decimals {
		used, err := wallet.IsCurrencyUsed(tx, old.Code)
		if err != nil {
			return err
		}
		if used {
			return fault.Conflict(wallet.CurrencyInUse)
		}
	}
	if old.IsEnabled && !next.IsEnabled {
		if err := wallet.CheckDisable(tx, old.Code); err != nil {
			return err
		}
	}
	return nil
}

// ApplyCurrency 写入货币字段, 名称去掉首尾空白
func ApplyCurrency(target *wallet.Currency, req *CurrencyRequest) {
	target.Name = strings.TrimSpace(req.Name)
	target.Decimals = req.Decimals
	target.SortOrder = req.SortOrder
	target.IsEnabled = req.IsEnabled
}

// currencyFields 货币的字段, 用于操作日志
func currencyFields(target *wallet.Currency) map[string]interface{} {
	return map[string]interface{}{
		"code":       target.Code,
		"name":       target.Name,
		"decimals":   target.Decimals,
		"sort_order": target.SortOrder,
		"is_enabled": target.IsEnabled,
	}
}
