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

package redeem

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

func init() {
	reward.RegisterBizType(BizRedeem, "兑换码奖励")
	mailbox.RegisterSource(SourceRedeem, "兑换码", BizRedeem)
	reward.RegisterBundleUsage("redeem_batches", "reward")
	condition.RegisterCurrencyUsage("redeem_batches", "requirements")
	audit.RegisterAction(ActionCreate, "生成兑换码")
	audit.RegisterAction(ActionUpdate, "修改兑换码批次")
	audit.RegisterAction(ActionDelete, "删除兑换码批次")
}

// InvalidError 批次配置不合法, Error 返回的提示可以直接展示给管理员
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *InvalidError) Kind() fault.Kind { return fault.KindInvalid }

// RejectedError 不能兑换, Error 返回的提示可以直接展示给玩家
type RejectedError struct {
	Reason string
}

func (e *RejectedError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *RejectedError) Kind() fault.Kind { return fault.KindForbidden }

// Validate 保存批次前校验配置, 校验后合并奖励中的同类项
//
// 配置不合法时返回 *InvalidError; 其他错误为查库失败等内部错误。名称需要调用方先去掉首尾空白。
func Validate(tx *gorm.DB, b *Batch) error {
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > maxNameLength {
		return &InvalidError{Reason: NameInvalid}
	}
	if b.MaxUses < 0 || b.MaxUses > maxCodeUses {
		return &InvalidError{Reason: MaxUsesInvalid}
	}
	if b.UserLimit < 0 || b.UserLimit > MaxBatchCodes {
		return &InvalidError{Reason: UserLimitInvalid}
	}
	bundle, err := reward.Check(tx, b.Reward)
	if err != nil {
		var invalid *reward.InvalidError
		if errors.As(err, &invalid) {
			return &InvalidError{Reason: fmt.Sprintf(RewardInvalid, invalid.Reason)}
		}
		return err
	}
	if bundle.IsEmpty() {
		return &InvalidError{Reason: RewardEmpty}
	}
	b.Reward = bundle
	if b.Requirements == nil {
		b.Requirements = []condition.Condition{}
	}
	if err := condition.Validate(tx, b.Requirements); err != nil {
		var conditionErr *condition.InvalidError
		if errors.As(err, &conditionErr) {
			return &InvalidError{Reason: fmt.Sprintf(RequirementInvalid, conditionErr.Error())}
		}
		return err
	}
	return nil
}

// Normalize 规范化兑换码: 去掉空白和连字符, 字母转为大写
//
// 保存和兑换时都先规范化, 玩家输入时不必区分大小写, 也可以带上分隔用的空格和连字符。
func Normalize(code string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code))
}

// ValidCode 规范化后的兑换码是否合法: 4-32 个字母、数字或汉字
func ValidCode(code string) bool {
	n := 0
	for _, r := range code {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
		n++
	}
	return n >= minCodeLength && n <= maxCodeLength
}

// Generate 随机生成 count 个互不相同的兑换码, 使用 crypto/rand, 无法被预测; 是否与已有的兑换码重复由保存时的唯一索引判断
func Generate(count int) []string {
	codes := make([]string, 0, count)
	seen := make(map[string]struct{}, count)
	buf := make([]byte, randomLength)
	for len(codes) < count {
		_, _ = rand.Read(buf)
		for i, b := range buf {
			// 字符表恰好 32 个字符, 取模后每个字符出现的概率相同
			buf[i] = codeAlphabet[int(b)%len(codeAlphabet)]
		}
		code := string(buf)
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		codes = append(codes, code)
	}
	return codes
}

// Result 兑换的结果
type Result struct {
	Name   string        `json:"name"`   // 批次的名称
	Reward []reward.Line `json:"reward"` // 邮件附件中的货币和物品, 在信箱中领取后才发放
}

// maxRedeemAttempts 批次配置并发修改时自动重试兑换事务的最大次数
const maxRedeemAttempts = 2

// errBatchChanged 兑换提交前检测到批次配置被管理员并发修改, 触发外层安全重试
var errBatchChanged = errors.New("redeem: batch changed concurrently")

// Redeem 用兑换码兑换奖励, input 为玩家输入的兑换码, 不需要先规范化
//
// 奖励以邮件发放, 玩家在信箱中领取附件: 已下架的物品在领取时按回收价折成货币, 货币已停用时暂时领不了, 不影响兑换。
// 同一用户的兑换在咨询锁上排队, 兑换码与批次在事务前段无锁读取校验, 提交前由带上限与批次版本条件的原子 UPDATE 累加已用次数,
// 既保证可使用次数与每人上限不被并发绕过, 又消除热门通用兑换码的行锁串行化与批次共享锁 MultiXact 争用。
// 兑换记录的唯一索引防止同一用户重复兑换同一个兑换码, 邮件的来源单号为兑换记录 ID, 再兜底一次。
// 兑换码不存在、批次已停用或已删除时都返回 CodeNotFound; 不满足使用条件或达到每人可兑换的个数时返回 *RejectedError。
func Redeem(ctx context.Context, userID uint64, input string) (*Result, error) {
	code := Normalize(input)
	if !ValidCode(code) {
		return nil, fault.NotFound(CodeNotFound)
	}
	expiresAt, err := mailbox.Expiry(ctx, 0)
	if err != nil {
		return nil, err
	}

	var (
		batch Batch
		sent  *mailbox.Sent
	)
	for attempt := 0; attempt < maxRedeemAttempts; attempt++ {
		batch, sent, err = redeemOnce(ctx, userID, code, expiresAt)
		if !errors.Is(err, errBatchChanged) {
			break
		}
	}
	if errors.Is(err, errBatchChanged) {
		return nil, fault.NotFound(CodeNotFound)
	}
	if err != nil {
		return nil, err
	}
	sent.Push(ctx)
	lines, err := reward.Lines(db.DB(ctx), batch.Reward)
	if err != nil {
		return nil, err
	}
	return &Result{Name: batch.Name, Reward: lines[0]}, nil
}

// redeemOnce 在单个事务内完成一次兑换码校验、写记录、发邮件与末尾原子计数递增
func redeemOnce(ctx context.Context, userID uint64, code string, expiresAt time.Time) (Batch, *mailbox.Sent, error) {
	var (
		batch Batch
		sent  *mailbox.Sent
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.Lock(tx, fmt.Sprintf("redeem:%d", userID)); err != nil {
			return err
		}

		// 输错兑换码、兑换码所在的批次已停用都很常见, 用 Find 查询, 查不到时不会被当成查询错误记进日志
		var target Code
		if err := tx.Where("code = ?", code).Limit(1).Find(&target).Error; err != nil {
			return err
		}
		if target.ID == 0 {
			return fault.NotFound(CodeNotFound)
		}
		if err := tx.Where("id = ? AND is_enabled", target.BatchID).Limit(1).Find(&batch).Error; err != nil {
			return err
		}
		if batch.ID == 0 {
			return fault.NotFound(CodeNotFound)
		}

		// 先看是否兑换过, 兑换过的用户在兑换码到期或兑换完之后看到的仍是已兑换
		var redeemed int64
		if err := tx.Model(&Record{}).Where("code_id = ? AND user_id = ?", target.ID, userID).Count(&redeemed).Error; err != nil {
			return err
		}
		if redeemed > 0 {
			return fault.Conflict(AlreadyRedeemed)
		}
		now := time.Now()
		if batch.Expired(now) {
			return fault.Conflict(CodeExpired)
		}
		if batch.MaxUses > 0 && target.Used >= batch.MaxUses {
			return fault.Conflict(CodeUsedUp)
		}
		if batch.UserLimit > 0 {
			var count int64
			if err := tx.Model(&Record{}).Where("batch_id = ? AND user_id = ?", batch.ID, userID).Count(&count).Error; err != nil {
				return err
			}
			if count >= int64(batch.UserLimit) {
				return &RejectedError{Reason: fmt.Sprintf(UserLimitReached, batch.UserLimit)}
			}
		}
		unmet, err := condition.FirstUnmet(tx, userID, batch.Requirements)
		if err != nil {
			return err
		}
		if unmet != nil {
			return &RejectedError{Reason: fmt.Sprintf(RequirementUnmet, unmet.Text)}
		}
		record := Record{BatchID: batch.ID, CodeID: target.ID, UserID: userID, Reward: batch.Reward}
		if err := tx.Create(&record).Error; err != nil {
			// 咨询锁之外的兜底, 正常不会走到
			if db.IsUniqueViolation(err) {
				return fault.Conflict(AlreadyRedeemed)
			}
			return err
		}

		// 邮件中不带兑换码
		if sent, err = mailbox.Send(tx, []mailbox.Mail{{
			UserID:      userID,
			Source:      SourceRedeem,
			SourceID:    strconv.FormatUint(record.ID, 10),
			Title:       batch.Name,
			Content:     mailContent,
			Attachments: batch.Reward,
			ExpiresAt:   expiresAt,
		}}); err != nil {
			return err
		}
		return incrementCodeUsed(tx, &target, &batch, now)
	})
	return batch, sent, err
}

// incrementCodeUsed 在事务末尾原子递增兑换码已用次数, 同时校验次数未超限且所属批次仍有效且未被并发修改
func incrementCodeUsed(tx *gorm.DB, target *Code, batch *Batch, now time.Time) error {
	result := tx.Exec(
		`UPDATE redeem_codes
		SET used = used + 1
		WHERE id = ?
			AND (? = 0 OR used < ?)
			AND EXISTS (
				SELECT 1 FROM redeem_batches
				WHERE id = ?
					AND deleted_at IS NULL
					AND is_enabled
					AND (expires_at IS NULL OR expires_at > ?)
					AND updated_at = ?
			)`,
		target.ID, batch.MaxUses, batch.MaxUses, batch.ID, now, batch.UpdatedAt,
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	return resolveRedeemConflict(tx, target.ID, batch.ID, now)
}

// resolveRedeemConflict 在原子计数更新未命中时重读最新兑换码和批次状态, 归类具体冲突原因
func resolveRedeemConflict(tx *gorm.DB, codeID, batchID uint64, now time.Time) error {
	var (
		currentCode  Code
		currentBatch Batch
	)
	if err := tx.Where("id = ?", codeID).Limit(1).Find(&currentCode).Error; err != nil {
		return err
	}
	if err := tx.Where("id = ?", batchID).Limit(1).Find(&currentBatch).Error; err != nil {
		return err
	}
	return classifyRedeemConflict(&currentCode, &currentBatch, now)
}

// classifyRedeemConflict 根据最新兑换码与批次状态归类兑换冲突对应的错误
func classifyRedeemConflict(currentCode *Code, currentBatch *Batch, now time.Time) error {
	if currentCode == nil || currentCode.ID == 0 || currentBatch == nil || currentBatch.ID == 0 || !currentBatch.IsEnabled {
		return fault.NotFound(CodeNotFound)
	}
	if currentBatch.Expired(now) {
		return fault.Conflict(CodeExpired)
	}
	if currentBatch.MaxUses > 0 && currentCode.Used >= currentBatch.MaxUses {
		return fault.Conflict(CodeUsedUp)
	}
	return errBatchChanged
}
