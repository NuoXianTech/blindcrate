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

package authadmin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/admin"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
	"gorm.io/gorm"
)

// 账号状态通知邮件
const (
	// SourceAccountNotice 邮件来源: 封禁与解封等账号状态通知
	SourceAccountNotice = "account_notice"
	// banMailTitle 封禁通知邮件的标题
	banMailTitle = "账号封禁通知"
	// unbanMailTitle 解封通知邮件的标题
	unbanMailTitle = "账号解封通知"
	// unbanMailContent 解封通知邮件的正文
	unbanMailContent = "你的账号封禁已被管理员提前解除, 现在可以正常登录使用。"
)

func init() {
	mailbox.RegisterSource(SourceAccountNotice, "账号通知")
}

// QueryUsersList 获取用户列表
func QueryUsersList(ctx context.Context, req *ListUsersRequest) (int64, []auth.User, error) {
	query := db.DB(ctx).Model(&auth.User{})
	if req.Keyword != "" {
		keyword := db.EscapeLike(strings.ToLower(req.Keyword)) + "%"
		query = query.Where("LOWER(username) LIKE ? OR (email <> '' AND LOWER(email) LIKE ?)", keyword, keyword)
	}
	if req.IsAdmin != nil {
		query = query.Where("is_admin = ?", *req.IsAdmin)
	}
	if req.IsDisabled != nil {
		query = query.Where("is_disabled = ?", *req.IsDisabled)
	}
	if req.IsBanned != nil {
		if *req.IsBanned {
			query = query.Where("banned_until > ?", time.Now())
		} else {
			query = query.Where("banned_until IS NULL OR banned_until <= ?", time.Now())
		}
	}
	return db.Paginate[auth.User](query, req.Current, req.Size, "id DESC")
}

// updateOtherUser 管理员修改其他用户的字段, 不允许操作自己
func updateOtherUser(ctx context.Context, operatorID, userID uint64, values map[string]interface{}) error {
	if operatorID == userID {
		return fault.Invalid(admin.CannotOperateSelf)
	}
	tx := db.DB(ctx).Model(&auth.User{}).Where("id = ?", userID).Updates(values)
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected == 0 {
		return fault.NotFound(auth.UserNotFound)
	}
	auth.InvalidateUserCache(ctx, userID)
	return nil
}

// updateOtherUserWithMail 在同一事务内修改其他用户字段并发送通知邮件, 提交后失效用户缓存并推送新邮件
func updateOtherUserWithMail(ctx context.Context, operatorID, userID uint64, values map[string]interface{}, mail mailbox.Mail) error {
	if operatorID == userID {
		return fault.Invalid(admin.CannotOperateSelf)
	}
	var sent *mailbox.Sent
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&auth.User{}).Where("id = ?", userID).Updates(values)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fault.NotFound(auth.UserNotFound)
		}
		var err error
		sent, err = mailbox.Send(tx, []mailbox.Mail{mail})
		return err
	})
	if err != nil {
		return err
	}
	auth.InvalidateUserCache(ctx, userID)
	sent.Push(ctx)
	return nil
}

// banMailContent 构造封禁通知邮件正文
func banMailContent(until time.Time, reason string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你的账号已被管理员封禁, 解封时间为 %s。", until.In(schedule.Location).Format("2006-01-02 15:04"))
	if trimmed := strings.TrimSpace(reason); trimmed != "" {
		fmt.Fprintf(&b, "原因: %s。", trimmed)
	}
	return b.String()
}

// maxBanDuration 封禁时长的上限, 多留一分钟给请求在路上的时间
const maxBanDuration = 3650*24*time.Hour + time.Minute

// doBanUser 封禁用户到指定时间并发送封禁通知邮件, 最多 3650 天
func doBanUser(ctx context.Context, operatorID, userID uint64, until time.Time, reason string) error {
	now := time.Now()
	if !until.After(now) {
		return fault.Invalid(BanUntilInvalid)
	}
	if until.After(now.Add(maxBanDuration)) {
		return fault.Invalid(BanTooLong)
	}
	return updateOtherUserWithMail(
		ctx, operatorID, userID,
		map[string]interface{}{"banned_until": until, "ban_reason": reason},
		mailbox.Mail{
			UserID:   userID,
			Source:   SourceAccountNotice,
			SourceID: fmt.Sprintf("ban:%d:%d", userID, now.UnixNano()),
			Title:    banMailTitle,
			Content:  banMailContent(until, reason),
		},
	)
}

// doUnbanUser 解除封禁并发送解封通知邮件
func doUnbanUser(ctx context.Context, operatorID, userID uint64) error {
	now := time.Now()
	return updateOtherUserWithMail(
		ctx, operatorID, userID,
		map[string]interface{}{"banned_until": nil, "ban_reason": ""},
		mailbox.Mail{
			UserID:   userID,
			Source:   SourceAccountNotice,
			SourceID: fmt.Sprintf("unban:%d:%d", userID, now.UnixNano()),
			Title:    unbanMailTitle,
			Content:  unbanMailContent,
		},
	)
}

// doSetUserDisabled 停用或启用用户
func doSetUserDisabled(ctx context.Context, operatorID, userID uint64, disabled bool) error {
	return updateOtherUser(ctx, operatorID, userID, map[string]interface{}{"is_disabled": disabled})
}

// doSetUserPassword 不核对原密码设置其他用户的密码
//
// 修改自己的密码要走 auth.ChangePassword 核对原密码, 防止登录状态被盗用后管理员账号被直接改掉密码。
func doSetUserPassword(ctx context.Context, operatorID, userID uint64, password string) error {
	if operatorID == userID {
		return fault.Invalid(admin.CannotOperateSelf)
	}
	return auth.UpdateUserPassword(ctx, userID, password)
}
