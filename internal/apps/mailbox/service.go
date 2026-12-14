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

package mailbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/ws"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() {
	reward.RegisterBizType(BizClaim, "邮件附件")
	reward.RegisterBundleUsage("mails", "attachments")
	reward.RegisterBundleUsage("mail_broadcasts", "attachments")
	condition.RegisterCurrencyUsage("mail_broadcasts", "requirements")
	audit.RegisterAction(ActionSend, "发送邮件")
	audit.RegisterAction(ActionBroadcast, "发送全服邮件")
	audit.RegisterAction(ActionRevoke, "撤回全服邮件")
	RegisterSource(SourceAdmin, "管理员发送")
	RegisterSource(SourceBroadcast, "全服邮件")
}

// Settings 游戏邮件的设置
var Settings = settings.Register(settings.Group[MailboxSettings]{
	Key:         "mailbox",
	Label:       "游戏邮件",
	Description: "游戏内邮件的有效期和保留封数",
	Category:    settings.CategoryGame,
	Sort:        30,
	Defaults:    func() *MailboxSettings { return &MailboxSettings{ExpireDays: 30, MaxKept: 100, RetentionDays: 30} },
})

// MailboxSettings 游戏邮件
type MailboxSettings struct {
	ExpireDays    int `json:"expire_days" label:"默认有效期" help:"发送时没有指定有效期的邮件在这么多天后过期, 过期后从信箱中消失, 附件不能再领取; 单位天" binding:"min=1,max=365"`
	MaxKept       int `json:"max_kept" label:"每人保留封数" help:"信箱中的邮件超过这个数量时, 每天定时移除最早的邮件, 附件未领取且未过期的邮件不移除" binding:"min=10,max=1000"`
	RetentionDays int `json:"retention_days" label:"过期邮件保留天数" help:"过期后再保留这么多天供后台查询, 之后每天定时删除" binding:"min=1,max=3650"`
}

// Source 一种邮件来源
type Source struct {
	Code  string `json:"code"`
	Label string `json:"label"` // 后台展示的名称, 如 "全服邮件"
}

var (
	// sources 已登记的邮件来源, 按登记顺序, 只在启动前写入
	sources []Source
	// sourcePattern 邮件来源的格式, 与 mails.source 的长度一致
	sourcePattern = regexp.MustCompile(`^[a-z0-9_]{1,16}$`)
)

// RegisterSource 登记一种邮件来源, 需要在启动前调用; 格式不正确或重复时 panic
func RegisterSource(code, label string) {
	if !sourcePattern.MatchString(code) || label == "" {
		panic(fmt.Sprintf("mailbox: invalid source %q", code))
	}
	if slices.ContainsFunc(sources, func(s Source) bool { return s.Code == code }) {
		panic(fmt.Sprintf("mailbox: source %s already registered", code))
	}
	sources = append(sources, Source{Code: code, Label: label})
}

// Sources 全部邮件来源, 按登记顺序
func Sources() []Source {
	return slices.Clone(sources)
}

// InvalidError 邮件内容不合法, Error 返回的提示可以直接展示给管理员
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *InvalidError) Kind() fault.Kind { return fault.KindInvalid }

// ValidateLetter 发送前校验邮件内容: 去掉首尾空白, 发件人为空时为 "系统", 合并附件中的同类项
//
// 不合法时返回 *InvalidError; 其他错误为查库失败等内部错误。
func ValidateLetter(tx *gorm.DB, l *Letter) error {
	l.Sender = strings.TrimSpace(l.Sender)
	if l.Sender == "" {
		l.Sender = defaultSender
	}
	if utf8.RuneCountInString(l.Sender) > maxSender {
		return &InvalidError{Reason: SenderInvalid}
	}
	l.Title = strings.TrimSpace(l.Title)
	if n := utf8.RuneCountInString(l.Title); n < 1 || n > maxTitle {
		return &InvalidError{Reason: TitleInvalid}
	}
	l.Content = strings.TrimSpace(l.Content)
	if utf8.RuneCountInString(l.Content) > maxContent {
		return &InvalidError{Reason: ContentInvalid}
	}
	attachments, err := reward.Check(tx, l.Attachments)
	if err != nil {
		var invalid *reward.InvalidError
		if errors.As(err, &invalid) {
			return &InvalidError{Reason: fmt.Sprintf(AttachmentInvalid, invalid.Reason)}
		}
		return err
	}
	l.Attachments = attachments
	return nil
}

// Expiry 有效期为 days 天的邮件的过期时间, days 为 0 时使用设置中的默认有效期
func Expiry(ctx context.Context, days int) (time.Time, error) {
	if days < 0 || days > MaxExpireDays {
		return time.Time{}, &InvalidError{Reason: ExpireInvalid}
	}
	if days == 0 {
		cfg, err := Settings.Get(ctx)
		if err != nil {
			return time.Time{}, err
		}
		days = cfg.ExpireDays
	}
	return time.Now().Add(time.Duration(days) * 24 * time.Hour), nil
}

// Sent 写入的邮件, 事务提交后调用 Push 通知收件人
type Sent struct {
	Count   int64 // 实际写入的封数, 来源单号已有邮件的不计
	userIDs []uint64
}

// Push 通知收件人重新获取未读数, 需要在事务提交后调用; 推送失败只记录日志
func (s *Sent) Push(ctx context.Context) {
	if s == nil || s.Count == 0 {
		return
	}
	if err := ws.SendToUsers(ctx, s.userIDs, MessageNew, nil); err != nil {
		logger.ErrorF(ctx, "[Mailbox] push new mail to %d users failed: %v", len(s.userIDs), err)
	}
}

// NotifyAll 通知全部在线用户重新获取未读数, 用于发送和撤回全服邮件; 推送失败只记录日志
func NotifyAll(ctx context.Context) {
	if err := ws.Broadcast(ctx, MessageNew, nil); err != nil {
		logger.ErrorF(ctx, "[Mailbox] broadcast new mail failed: %v", err)
	}
}

// Send 写入邮件, 同一来源单号对同一用户已有邮件(包括已删除的)时跳过; tx 可以是调用方的事务
//
// 内容由调用方保证合法, 通常用 ValidateLetter 校验一次后发给多人; 发件人为空时为 "系统", 过期时间为空时按默认有效期。
// 来源需要用 RegisterSource 登记, 来源单号不能为空。mails 不会被修改。
// 返回的 Sent 仅包含实际新写入的封数和收件人, 被幂等跳过的收件人不会收到重复推送。
func Send(tx *gorm.DB, mails []Mail) (*Sent, error) {
	if len(mails) == 0 {
		return &Sent{}, nil
	}
	var defaultExpiry time.Time
	rows := make([]Mail, len(mails))
	for i, m := range mails {
		if !slices.ContainsFunc(sources, func(s Source) bool { return s.Code == m.Source }) {
			return nil, fmt.Errorf("mailbox: unknown source %q", m.Source)
		}
		if m.SourceID == "" || len(m.SourceID) > maxSourceIDLen || m.UserID == 0 {
			return nil, fmt.Errorf("mailbox: invalid source id %q for user %d", m.SourceID, m.UserID)
		}
		if m.Sender == "" {
			m.Sender = defaultSender
		}
		if m.ExpiresAt.IsZero() {
			if defaultExpiry.IsZero() {
				var err error
				if defaultExpiry, err = Expiry(db.TxContext(tx), 0); err != nil {
					return nil, err
				}
			}
			m.ExpiresAt = defaultExpiry
		}
		m.ID, m.ReadAt, m.ClaimedAt, m.DeletedAt = 0, nil, nil, gorm.DeletedAt{}
		rows[i] = m
	}

	var count int64
	users := map[uint64]struct{}{}
	for start := 0; start < len(rows); start += sendBatchSize {
		end := min(start+sendBatchSize, len(rows))
		inserted, err := insertMailBatch(tx, rows[start:end])
		if err != nil {
			return nil, err
		}
		count += int64(len(inserted))
		for _, uid := range inserted {
			users[uid] = struct{}{}
		}
	}
	return &Sent{Count: count, userIDs: slices.Sorted(maps.Keys(users))}, nil
}

// insertMailBatch 批量写入邮件并通过 RETURNING user_id 精确收回实际插入的收件人
func insertMailBatch(tx *gorm.DB, batch []Mail) ([]uint64, error) {
	query, args, err := buildInsertMailBatchSQL(batch)
	if err != nil {
		return nil, err
	}
	var inserted []uint64
	if err := tx.Raw(query, args...).Scan(&inserted).Error; err != nil {
		return nil, err
	}
	return inserted, nil
}

// buildInsertMailBatchSQL 构造带幂等跳过和 RETURNING user_id 的批量写入语句
func buildInsertMailBatchSQL(batch []Mail) (string, []any, error) {
	var b strings.Builder
	b.WriteString("INSERT INTO mails (user_id, source, source_id, sender, title, content, attachments, expires_at) VALUES ")
	args := make([]any, 0, len(batch)*8)
	for i, m := range batch {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(?, ?, ?, ?, ?, ?, ?::jsonb, ?)")
		raw, err := json.Marshal(m.Attachments)
		if err != nil {
			return "", nil, err
		}
		args = append(args, m.UserID, m.Source, m.SourceID, m.Sender, m.Title, m.Content, string(raw), m.ExpiresAt)
	}
	b.WriteString(" ON CONFLICT (source, source_id, user_id) DO NOTHING RETURNING user_id")
	return b.String(), args, nil
}

// broadcastFlight 合并同一进程内的有效全服邮件缓存回源, 避免全服广播后瞬间击穿数据库
var broadcastFlight singleflight.Group

// BroadcastLockKey 全服邮件展开与撤回互斥使用的事务级咨询锁键
func BroadcastLockKey(broadcastID uint64) string {
	return fmt.Sprintf("mailbox:broadcast:%d", broadcastID)
}

// InvalidateBroadcastCache 主动失效有效全服邮件缓存, 在创建或撤回全服邮件提交后、全服推送前调用
func InvalidateBroadcastCache(ctx context.Context) {
	if db.Redis == nil {
		return
	}
	if err := db.Redis.Del(ctx, activeBroadcastsCacheKey).Err(); err != nil {
		logger.WarnF(ctx, "[Mailbox] invalidate active broadcasts cache failed: %v", err)
	}
}

// loadActiveBroadcasts 读取当前未撤回且未过期的全服邮件列表, 优先走 Redis 缓存并以 singleflight 合并回源
func loadActiveBroadcasts(ctx context.Context, now time.Time) ([]Broadcast, error) {
	if db.Redis != nil {
		raw, err := db.Redis.Get(ctx, activeBroadcastsCacheKey).Bytes()
		if err == nil {
			var broadcasts []Broadcast
			if err := json.Unmarshal(raw, &broadcasts); err == nil {
				return broadcasts, nil
			}
		} else if !errors.Is(err, redis.Nil) {
			logger.WarnF(ctx, "[Mailbox] read active broadcasts cache failed: %v", err)
		}
	}

	ch := broadcastFlight.DoChan("active", func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), broadcastLoadTimeout)
		defer cancel()

		var broadcasts []Broadcast
		if err := db.DB(sfCtx).
			Where("revoked_at IS NULL AND expires_at > ?", now).
			Order("id").Find(&broadcasts).Error; err != nil {
			return nil, err
		}
		if db.Redis != nil {
			if raw, err := json.Marshal(broadcasts); err == nil {
				if err := db.Redis.Set(sfCtx, activeBroadcastsCacheKey, raw, activeBroadcastsCacheTTL).Err(); err != nil {
					logger.WarnF(sfCtx, "[Mailbox] write active broadcasts cache failed: %v", err)
				}
			}
		}
		return broadcasts, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.([]Broadcast), nil
	}
}

// filterEligibleBroadcasts 筛出在 now 仍有效且覆盖用户注册时间的全服邮件
func filterEligibleBroadcasts(broadcasts []Broadcast, registeredAt, now time.Time) []Broadcast {
	eligible := make([]Broadcast, 0, len(broadcasts))
	for _, b := range broadcasts {
		if b.RevokedAt != nil || !b.ExpiresAt.After(now) {
			continue
		}
		if b.RegisteredBefore != nil && !b.RegisteredBefore.After(registeredAt) {
			continue
		}
		eligible = append(eligible, b)
	}
	return eligible
}

// filterUnexpandedBroadcasts 剔除已经展开过(包含软删除)的全服邮件
func filterUnexpandedBroadcasts(broadcasts []Broadcast, expandedSourceIDs []string) []Broadcast {
	if len(expandedSourceIDs) == 0 {
		return broadcasts
	}
	expanded := make(map[string]struct{}, len(expandedSourceIDs))
	for _, id := range expandedSourceIDs {
		expanded[id] = struct{}{}
	}
	pending := make([]Broadcast, 0, len(broadcasts))
	for _, b := range broadcasts {
		if _, ok := expanded[strconv.FormatUint(b.ID, 10)]; ok {
			continue
		}
		pending = append(pending, b)
	}
	return pending
}

// Expand 把用户可以收到、还没有展开过的全服邮件写成用户自己的邮件
//
// 在玩家打开信箱或获取未读数时调用; 不满足收件条件的全服邮件这次跳过, 之后满足时仍会展开。
// 先在事务外基于缓存做注册时间、已展开记录和收件条件过滤, 仅确有可展开邮件时才开启写事务;
// 写事务内通过共享咨询锁(BroadcastLockKey)与撤回的排他咨询锁互斥, 避免全服通知时在 mail_broadcasts 上产生 MultiXact 风暴。
func Expand(ctx context.Context, user *auth.User) error {
	now := time.Now()
	active, err := loadActiveBroadcasts(ctx, now)
	if err != nil {
		return err
	}
	candidates := filterEligibleBroadcasts(active, user.CreatedAt, now)
	if len(candidates) == 0 {
		return nil
	}

	sourceIDs := make([]string, len(candidates))
	for i, b := range candidates {
		sourceIDs[i] = strconv.FormatUint(b.ID, 10)
	}
	// 包含软删除邮件: 玩家删过或超限移除的全服邮件仍占用来源单号, 不再重复展开
	var existing []string
	if err := db.DB(ctx).Unscoped().Model(&Mail{}).
		Where("source = ? AND source_id IN ? AND user_id = ?", SourceBroadcast, sourceIDs, user.ID).
		Pluck("source_id", &existing).Error; err != nil {
		return err
	}
	pending := filterUnexpandedBroadcasts(candidates, existing)
	if len(pending) == 0 {
		return nil
	}

	reqGroups := make([][]condition.Condition, len(pending))
	for i, b := range pending {
		reqGroups[i] = b.Requirements
	}
	evalTx, err := condition.Prepare(db.DB(ctx), user.ID, reqGroups...)
	if err != nil {
		return err
	}

	ready := make([]Broadcast, 0, len(pending))
	for _, b := range pending {
		unmet, err := condition.FirstUnmet(evalTx, user.ID, b.Requirements)
		if err != nil {
			return err
		}
		if unmet == nil {
			ready = append(ready, b)
		}
	}
	if len(ready) == 0 {
		return nil
	}

	slices.SortFunc(ready, func(a, b Broadcast) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		readyIDs := make([]uint64, len(ready))
		for i, b := range ready {
			// 按升序对全服邮件加共享咨询锁, 并发展开互不阻塞, 仅与后台撤回互斥
			if err := db.LockShared(tx, BroadcastLockKey(b.ID)); err != nil {
				return err
			}
			readyIDs[i] = b.ID
		}

		// 持锁后再次确认未在等待期间被撤回或过期
		var activeIDs []uint64
		if err := tx.Model(&Broadcast{}).
			Where("id IN ? AND revoked_at IS NULL AND expires_at > ?", readyIDs, time.Now()).
			Pluck("id", &activeIDs).Error; err != nil {
			return err
		}
		if len(activeIDs) == 0 {
			return nil
		}
		activeSet := make(map[uint64]struct{}, len(activeIDs))
		for _, id := range activeIDs {
			activeSet[id] = struct{}{}
		}

		mails := make([]Mail, 0, len(activeIDs))
		for _, b := range ready {
			if _, ok := activeSet[b.ID]; !ok {
				continue
			}
			mails = append(mails, Mail{
				UserID:      user.ID,
				Source:      SourceBroadcast,
				SourceID:    strconv.FormatUint(b.ID, 10),
				Sender:      b.Sender,
				Title:       b.Title,
				Content:     b.Content,
				Attachments: b.Attachments,
				ExpiresAt:   b.ExpiresAt,
			})
		}
		_, err := Send(tx, mails)
		return err
	})
}

// visible 用户信箱中的邮件: 未删除且未过期
func visible(tx *gorm.DB, userID uint64, now time.Time) *gorm.DB {
	return tx.Model(&Mail{}).Where("user_id = ? AND expires_at > ?", userID, now)
}

// Counts 信箱中未读和附件未领取的封数
type Counts struct {
	Unread    int64 `json:"unread"`
	Claimable int64 `json:"claimable"`
}

// QueryCounts 先展开全服邮件, 再统计未读和附件未领取的封数
func QueryCounts(ctx context.Context, user *auth.User) (*Counts, error) {
	if err := Expand(ctx, user); err != nil {
		return nil, err
	}
	var counts Counts
	if err := visible(db.DB(ctx), user.ID, time.Now()).
		Select("COUNT(*) FILTER (WHERE read_at IS NULL) AS unread, COUNT(*) FILTER (WHERE claimed_at IS NULL AND attachments <> '{}'::jsonb) AS claimable").
		Scan(&counts).Error; err != nil {
		return nil, err
	}
	return &counts, nil
}

// MailView 玩家看到的邮件, 附件带名称
type MailView struct {
	ID          uint64        `json:"id"`
	Source      string        `json:"source"`
	Sender      string        `json:"sender"`
	Title       string        `json:"title"`
	Content     string        `json:"content"`
	Attachments []reward.Line `json:"attachments"`
	ReadAt      *time.Time    `json:"read_at"`
	ClaimedAt   *time.Time    `json:"claimed_at"`
	ExpiresAt   time.Time     `json:"expires_at"`
	CreatedAt   time.Time     `json:"created_at"`
}

// QueryMails 先展开全服邮件, 再分页获取信箱中的邮件, 从新到旧
func QueryMails(ctx context.Context, user *auth.User, offset, limit int) (int64, []MailView, error) {
	if err := Expand(ctx, user); err != nil {
		return 0, nil, err
	}
	tx := db.DB(ctx)
	query := visible(tx, user.ID, time.Now())
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}
	var mails []Mail
	if err := query.Order("id DESC").Offset(offset).Limit(limit).Find(&mails).Error; err != nil {
		return 0, nil, err
	}
	bundles := make([]reward.Bundle, len(mails))
	for i, m := range mails {
		bundles[i] = m.Attachments
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return 0, nil, err
	}
	views := make([]MailView, len(mails))
	for i, m := range mails {
		views[i] = MailView{
			ID:          m.ID,
			Source:      m.Source,
			Sender:      m.Sender,
			Title:       m.Title,
			Content:     m.Content,
			Attachments: lines[i],
			ReadAt:      m.ReadAt,
			ClaimedAt:   m.ClaimedAt,
			ExpiresAt:   m.ExpiresAt,
			CreatedAt:   m.CreatedAt,
		}
	}
	return total, views, nil
}

// lockMail 锁定用户信箱中的一封邮件, 包括已过期的
func lockMail(tx *gorm.DB, userID, mailID uint64) (*Mail, error) {
	var m Mail
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", mailID, userID).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fault.NotFound(MailNotFound)
		}
		return nil, err
	}
	return &m, nil
}

// Read 标记为已读, 已读的邮件不变
func Read(ctx context.Context, userID, mailID uint64) error {
	return db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lockMail(tx, userID, mailID)
		if err != nil {
			return err
		}
		if m.ReadAt != nil {
			return nil
		}
		return tx.Model(m).UpdateColumn("read_at", time.Now()).Error
	})
}

// ReadAll 把信箱中的未读邮件全部标记为已读, 返回标记的封数
func ReadAll(ctx context.Context, userID uint64) (int64, error) {
	now := time.Now()
	result := visible(db.DB(ctx), userID, now).Where("read_at IS NULL").UpdateColumn("read_at", now)
	return result.RowsAffected, result.Error
}

// Delete 从信箱中删除, 附件未领取且未过期的邮件不能删除
func Delete(ctx context.Context, userID, mailID uint64) error {
	return db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lockMail(tx, userID, mailID)
		if err != nil {
			return err
		}
		if m.Claimable(time.Now()) {
			return fault.Conflict(UnclaimedAttachments)
		}
		return tx.Delete(m).Error
	})
}

// ClaimResult 领取附件的结果
type ClaimResult struct {
	Claimed  int           `json:"claimed"`  // 领取了附件的封数
	Skipped  int           `json:"skipped"`  // 附件暂时无法领取而跳过的封数, 只有一键领取会跳过
	Received []reward.Line `json:"received"` // 实际得到的货币和物品, 已下架的物品按回收价折成了货币
}

// Claim 领取一封邮件的附件, 同时标记为已读
//
// 附件中已下架或已删除的物品按回收价折成货币; 货币已停用时返回 AttachmentUnavailable, 可以之后再领取。
func Claim(ctx context.Context, userID, mailID uint64) (*ClaimResult, error) {
	received, err := claim(ctx, userID, mailID)
	if err != nil {
		return nil, err
	}
	lines, err := reward.Lines(db.DB(ctx), received)
	if err != nil {
		return nil, err
	}
	return &ClaimResult{Claimed: 1, Received: lines[0]}, nil
}

// ClaimAll 领取信箱中全部可以领取的附件, 从旧到新, 一次最多 maxClaimAll 封
//
// 在单个事务内按邮件 ID 顺序锁定待领邮件, 一次性预处理附件并按统一顺序锁齐用户背包与余额行;
// 单封邮件附件暂时无法领取时通过及时释放的保存点跳过, 其余邮件批量更新状态并在提交后合并推送。
func ClaimAll(ctx context.Context, userID uint64) (*ClaimResult, error) {
	var (
		deliveries []*reward.Delivery
		skipped    int
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		var mails []Mail
		if err := visible(tx, userID, now).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("claimed_at IS NULL AND attachments <> '{}'::jsonb").
			Order("id").Limit(maxClaimAll).Find(&mails).Error; err != nil {
			return err
		}
		if len(mails) == 0 {
			return nil
		}

		rawBundles := make([]reward.Bundle, len(mails))
		for i, m := range mails {
			rawBundles[i] = m.Attachments
		}
		prepared, prepErrs, err := reward.PrepareBatch(tx, rawBundles)
		if err != nil {
			return err
		}

		type pendingMail struct {
			mail   Mail
			bundle reward.Bundle
		}
		pending := make([]pendingMail, 0, len(mails))
		lockBundles := make([]reward.Bundle, 0, len(mails))
		for i, m := range mails {
			if prepErrs[i] != nil {
				if attachmentFailureError(prepErrs[i]) != nil {
					skipped++
					continue
				}
				return prepErrs[i]
			}
			pending = append(pending, pendingMail{mail: m, bundle: prepared[i]})
			lockBundles = append(lockBundles, prepared[i])
		}
		if len(pending) == 0 {
			return nil
		}

		// 一次按统一顺序锁齐全部涉及的背包和余额行, 避免循环发放时与并发操作死锁
		if err := reward.Lock(tx, userID, lockBundles...); err != nil {
			return err
		}

		claimedIDs := make([]uint64, 0, len(pending))
		deliveries = make([]*reward.Delivery, 0, len(pending))
		for _, entry := range pending {
			var delivery *reward.Delivery
			spErr := db.WithSavePoint(tx, claimAllSavePoint, func() error {
				bizID := strconv.FormatUint(entry.mail.ID, 10)
				var err error
				delivery, err = reward.DeliverPrepared(tx, &reward.ApplyRequest{
					UserID:         userID,
					Bundle:         entry.bundle,
					BizType:        BizClaim,
					BizID:          bizID,
					IdempotencyKey: "mail:" + bizID,
					Remark:         entry.mail.Title,
				})
				return err
			})
			if spErr != nil {
				if attachmentFailureError(spErr) != nil {
					skipped++
					continue
				}
				return spErr
			}
			claimedIDs = append(claimedIDs, entry.mail.ID)
			deliveries = append(deliveries, delivery)
		}
		if len(claimedIDs) == 0 {
			return nil
		}
		return tx.Model(&Mail{}).Where("id IN ? AND user_id = ?", claimedIDs, userID).UpdateColumns(map[string]any{
			"claimed_at": now,
			"read_at":    gorm.Expr("COALESCE(read_at, ?)", now),
		}).Error
	})
	if err != nil {
		return nil, err
	}

	reward.PushDeliveries(ctx, deliveries...)
	received, err := reward.ReceivedLines(db.DB(ctx), deliveries...)
	if err != nil {
		return nil, err
	}
	return &ClaimResult{
		Claimed:  len(deliveries),
		Skipped:  skipped,
		Received: received,
	}, nil
}

// attachmentFailureError 将附件内容本身不可发放的错误转换为邮件模块错误, 非附件内容错误返回 nil
func attachmentFailureError(err error) error {
	switch reward.FailureOf(err) {
	case reward.Unavailable:
		return fault.Forbidden(AttachmentUnavailable)
	case reward.TooLarge:
		return fault.Forbidden(AttachmentTooLarge)
	default:
		return nil
	}
}

// claim 在一个事务中领取一封邮件的附件, 返回实际发放的内容
func claim(ctx context.Context, userID, mailID uint64) (reward.Bundle, error) {
	var delivery *reward.Delivery
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lockMail(tx, userID, mailID)
		if err != nil {
			return err
		}
		now := time.Now()
		switch {
		case m.Attachments.IsEmpty():
			return fault.Conflict(NoAttachments)
		case m.ClaimedAt != nil:
			return fault.Conflict(AlreadyClaimed)
		case !now.Before(m.ExpiresAt):
			return fault.Conflict(MailExpired)
		}
		// 附件发不出时不记领取, 附件中的物品重新上架后还可以领
		bizID := strconv.FormatUint(m.ID, 10)
		delivery, err = reward.Deliver(tx, &reward.ApplyRequest{
			UserID:         userID,
			Bundle:         m.Attachments,
			BizType:        BizClaim,
			BizID:          bizID,
			IdempotencyKey: "mail:" + bizID,
			Remark:         m.Title,
		})
		if failure := attachmentFailureError(err); failure != nil {
			return failure
		}
		if err != nil {
			return err
		}
		return tx.Model(m).UpdateColumns(map[string]any{
			"claimed_at": now,
			"read_at":    gorm.Expr("COALESCE(read_at, ?)", now),
		}).Error
	})
	if err != nil {
		return reward.Bundle{}, err
	}
	delivery.Push(ctx)
	return delivery.Bundle, nil
}
