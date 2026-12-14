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

package economy

import (
	"strconv"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/ledger"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
)

func init() {
	auth.OnRegister(grantSignup)
	ledger.RegisterBizType(ledger.KindWallet, BizSignupGrant, "新手资金")
	mailbox.RegisterSource(SourceWelcome, "新手欢迎", BizSignupGrant)
	wallet.RegisterCurrencyUsage("settings.economy", checkEconomyCurrency)
}

// checkEconomyCurrency 检查经济设置中是否以指定货币作为基础货币配置了金额类参数
func checkEconomyCurrency(tx *gorm.DB, code string) (bool, error) {
	cfg, err := settings.Economy.Load(tx)
	if err != nil {
		return false, err
	}
	return cfg.BaseCurrency == code && (cfg.SignupGrant > 0 || cfg.PveDailyProfitCap > 0), nil
}

// grantSignup 在注册的事务内以欢迎邮件发放新手资金, 金额为 0 或没有选择基础货币时不发送
//
// 发信失败只记录日志, 不影响注册; 在保存点中执行, 失败时只回滚发信本身。
// 新用户还没有连接, 不推送新邮件通知。
func grantSignup(tx *gorm.DB, user *auth.User) error {
	ctx := tx.Statement.Context
	cfg, err := settings.Economy.Get(ctx)
	if err != nil {
		logger.ErrorF(ctx, "[Economy] grant signup to %d failed: %v", user.ID, err)
		return nil
	}
	if cfg.SignupGrant == 0 || cfg.BaseCurrency == "" {
		return nil
	}

	userID := strconv.FormatUint(user.ID, 10)
	err = tx.Transaction(func(tx *gorm.DB) error {
		_, err := mailbox.Send(tx, []mailbox.Mail{{
			UserID:   user.ID,
			Source:   SourceWelcome,
			SourceID: userID,
			Title:    welcomeMailTitle,
			Content:  welcomeMailContent,
			Attachments: reward.Bundle{
				Currencies: []reward.CurrencyLine{{Currency: cfg.BaseCurrency, Amount: int64(cfg.SignupGrant)}},
			},
		}})
		return err
	})
	if err != nil {
		logger.ErrorF(ctx, "[Economy] grant signup to %d failed: %v", user.ID, err)
	}
	return nil
}
