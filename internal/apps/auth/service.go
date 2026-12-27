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

package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/mail"
	"gorm.io/gorm"
)

func init() {
	audit.RegisterAction(ActionLogin, "登录")
	audit.RegisterAction(ActionLoginFailed, "登录失败")
	audit.RegisterAction(ActionRegister, "注册")
	audit.RegisterAction(ActionLogout, "退出登录")
	audit.RegisterAction(ActionChangePassword, "修改密码")
	audit.RegisterAction(ActionVerifyEmail, "绑定邮箱")
	audit.RegisterAction(ActionUpdateProfile, "修改资料")
	audit.RegisterAction(ActionUserUpdate, "修改用户资料")
	audit.RegisterAction(ActionUserBan, "封禁用户")
	audit.RegisterAction(ActionUserUnban, "解除封禁")
	audit.RegisterAction(ActionUserDisable, "停用用户")
	audit.RegisterAction(ActionUserEnable, "启用用户")
	audit.RegisterAction(ActionUserPasswordUpdate, "修改用户密码")
}

const (
	authUserCacheTTL     = 30 * time.Second
	authUserCacheMaxSize = 10000
)

var authUsersCache = cache.NewKeyed[uint64, User](
	cache.NamespaceAuthUsers,
	authUserCacheTTL,
	authUserCacheMaxSize,
	func(id uint64) string { return strconv.FormatUint(id, 10) },
	func(raw string) (uint64, bool) {
		id, err := strconv.ParseUint(raw, 10, 64)
		return id, err == nil
	},
)

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func cloneUser(u User) *User {
	u.EmailVerifiedAt = cloneTimePtr(u.EmailVerifiedAt)
	u.BannedUntil = cloneTimePtr(u.BannedUntil)
	u.LastLoginAt = cloneTimePtr(u.LastLoginAt)
	return &u
}

// loadUserByID 通过短 TTL 进程内缓存按主键加载用户, 返回独立副本避免调用方修改缓存状态
func loadUserByID(ctx context.Context, userID uint64) (*User, error) {
	return loadUser(ctx, nil, userID)
}

// CachedUser 通过短 TTL 进程内缓存加载用户副本, 处于 Bypass 上下文时沿用调用方事务 tx
func CachedUser(tx *gorm.DB, userID uint64) (*User, error) {
	return loadUser(db.TxContext(tx), tx, userID)
}

// WhereActive 给已关联 users 表的查询附加有效账号过滤条件: 未停用且在 at 时刻未处于封禁中;
// at 为零值时按数据库当前时间 NOW() 判断
func WhereActive(query *gorm.DB, at time.Time) *gorm.DB {
	if at.IsZero() {
		return query.Where("users.is_disabled = FALSE AND (users.banned_until IS NULL OR users.banned_until <= NOW())")
	}
	return query.Where("users.is_disabled = FALSE AND (users.banned_until IS NULL OR users.banned_until <= ?)", at)
}

// ActiveUsers 返回有效用户 ID 的子查询, 可用于 Where("user_id IN (?)", auth.ActiveUsers(tx, at))
func ActiveUsers(tx *gorm.DB, at time.Time) *gorm.DB {
	return WhereActive(tx.Model(&User{}).Select("users.id"), at)
}

func loadUser(ctx context.Context, tx *gorm.DB, userID uint64) (*User, error) {
	u, err := authUsersCache.Get(ctx, userID, func(loadCtx context.Context) (User, error) {
		var row User
		if err := cache.LoaderDB(tx, loadCtx).Where("id = ?", userID).First(&row).Error; err != nil {
			return User{}, err
		}
		return row, nil
	})
	if err != nil {
		return nil, err
	}
	return cloneUser(u), nil
}

// InvalidateUserCache 在用户信息、密码、邮箱或封禁/停用状态变更后失效该用户的跨实例鉴权缓存
func InvalidateUserCache(ctx context.Context, userID uint64) {
	cache.InvalidateKey(ctx, cache.NamespaceAuthUsers, strconv.FormatUint(userID, 10))
}

// RegisterHook 在注册的事务内、创建用户之后执行, 返回错误时注册失败并回滚
type RegisterHook func(tx *gorm.DB, user *User) error

// registerHooks 已注册的注册钩子, 只在服务启动前写入
var registerHooks []RegisterHook

// OnRegister 添加注册钩子, 需要在服务启动前调用, 按添加顺序执行
//
// 其他模块依赖 auth, auth 不能反过来依赖它们, 注册时要做的事通过钩子接入。
func OnRegister(hook RegisterHook) {
	registerHooks = append(registerHooks, hook)
}

// SessionRevokeHook 在用户 session 被主动吊销(登出、改密码、封禁、停用或管理员改密)后触发
//
// sessionID 非空表示仅吊销该指定 session; 否则表示吊销该用户除 keepSessionID 外的所有 session(keepSessionID 为空时为全部)。
type SessionRevokeHook func(ctx context.Context, userID uint64, sessionID, keepSessionID string)

var (
	sessionRevokeHooks   []SessionRevokeHook
	sessionRevokeHooksMu sync.RWMutex
)

// OnSessionRevoke 添加 session 吊销钩子, 供长连接等模块实时断开已失效会话
func OnSessionRevoke(hook SessionRevokeHook) {
	if hook == nil {
		return
	}
	sessionRevokeHooksMu.Lock()
	sessionRevokeHooks = append(sessionRevokeHooks, hook)
	sessionRevokeHooksMu.Unlock()
}

// notifySessionRevoked 通知已注册的钩子有 session 被主动吊销
func notifySessionRevoked(ctx context.Context, userID uint64, sessionID, keepSessionID string) {
	sessionRevokeHooksMu.RLock()
	hooks := append([]SessionRevokeHook(nil), sessionRevokeHooks...)
	sessionRevokeHooksMu.RUnlock()
	for _, hook := range hooks {
		hook(ctx, userID, sessionID, keepSessionID)
	}
}

// doLogin 用户名或已验证邮箱 + 密码登录
func doLogin(ctx context.Context, identifier, password string) (*User, error) {
	// query user, 用户名不允许包含 "@", 据此区分邮箱
	var user User
	query := db.DB(ctx)
	if strings.Contains(identifier, "@") {
		authSettings, err := settings.Auth.Get(ctx)
		if err != nil {
			return nil, err
		}
		if !authSettings.EmailLoginEnabled {
			return nil, fault.Forbidden(EmailLoginDisabled)
		}
		query = query.Where("email <> '' AND LOWER(email) = LOWER(?) AND email_verified_at IS NOT NULL", identifier)
	} else {
		query = query.Where("LOWER(username) = LOWER(?)", identifier)
	}
	tx := query.First(&user)
	if tx.Error != nil {
		if !errors.Is(tx.Error, gorm.ErrRecordNotFound) {
			return nil, tx.Error
		}
		// 用户不存在时也走一次 bcrypt,让两种失败的耗时接近
		compareDummyPassword(password)
		return nil, fault.Unauthenticated(InvalidCredentials)
	}

	// verify password
	if !user.HasPassword() {
		compareDummyPassword(password)
		return nil, fault.Unauthenticated(InvalidCredentials)
	}
	if err := comparePassword(user.PasswordHash, password); err != nil {
		return nil, fault.Unauthenticated(InvalidCredentials)
	}

	// check status
	if err := user.CheckDisabled(); err != nil {
		return nil, err
	}
	if err := user.CheckBan(); err != nil {
		return nil, err
	}

	// update last login
	if err := user.UpdateLastLogin(db.DB(ctx)); err != nil {
		logger.ErrorF(ctx, "[Login] update last login failed: %v", err)
	} else {
		InvalidateUserCache(ctx, user.ID)
	}

	return &user, nil
}

// registerBootstrapLockKey 仅在系统尚未创建首个管理员时使用的事务级咨询锁键
const registerBootstrapLockKey = "register"

// hasAnyUser 系统中是否已存在至少一名用户
func hasAnyUser(tx *gorm.DB) (bool, error) {
	var exists bool
	if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM users)").Scan(&exists).Error; err != nil {
		return false, err
	}
	return exists, nil
}

// checkRegistrationPolicy 校验当前是否允许注册以及是否必须填写邮箱
//
// 系统中还没有用户时不受注册开关和必填邮箱限制(此时邮件通常尚未配置), 保证总能创建出第一个管理员。
func checkRegistrationPolicy(authSettings *settings.AuthSettings, hasUser bool, email string) error {
	if hasUser && !authSettings.RegisterEnabled {
		return fault.Forbidden(RegisterClosed)
	}
	if authSettings.RegisterEmailRequired && hasUser && email == "" {
		return fault.Invalid(EmailRequired)
	}
	return nil
}

// doRegister 注册新用户, 系统中第一个注册的用户自动成为管理员
//
// 开启注册时验证邮箱后需要 doSendRegisterCode 发出的验证码, 通过后邮箱直接记为已验证; 未开启时忽略 rawEmail 和 code。
// 常态注册不加全局咨询锁, 由用户名和邮箱唯一索引保证并发安全; 仅在系统尚无用户时加锁串行化, 确保只有一个首用户成为管理员。
func doRegister(ctx context.Context, username, password, rawEmail, code string) (*User, error) {
	if err := validateUsername(username); err != nil {
		return nil, err
	}
	if err := validatePassword(password); err != nil {
		return nil, err
	}

	authSettings, err := settings.Auth.Get(ctx)
	if err != nil {
		return nil, err
	}
	var email string
	if authSettings.RegisterEmailRequired && strings.TrimSpace(rawEmail) != "" {
		if email, err = normalizeEmail(authSettings, rawEmail); err != nil {
			return nil, err
		}
	}

	// 先在事务外做无锁检查与 Redis 验证码校验, 避免无效请求耗费 bcrypt CPU 或在数据库事务内等待网络 I/O
	hasUser, err := hasAnyUser(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	if err := checkRegistrationPolicy(authSettings, hasUser, email); err != nil {
		return nil, err
	}
	if authSettings.RegisterEmailRequired && email != "" {
		if err := verifyRegisterCode(ctx, email, code); err != nil {
			return nil, err
		}
	}

	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	user := User{Username: username, PasswordHash: hash, Nickname: username}
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 仅首次引导管理员时使用全局咨询锁并二次确认, 避免并发抢占首个管理员资格
		if !hasUser {
			if err := db.Lock(tx, registerBootstrapLockKey); err != nil {
				return err
			}
			if hasUser, err = hasAnyUser(tx); err != nil {
				return err
			}
			if err := checkRegistrationPolicy(authSettings, hasUser, email); err != nil {
				return err
			}
		}

		var usernameTaken bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM users WHERE LOWER(username) = LOWER(?))", username).Scan(&usernameTaken).Error; err != nil {
			return err
		}
		if usernameTaken {
			return fault.Conflict(UsernameTaken)
		}

		user.IsAdmin = !hasUser

		// 注册成功后直接登录, 创建用户时一并记录首次登录时间
		now := time.Now()
		user.LastLoginAt = &now

		if authSettings.RegisterEmailRequired && email != "" {
			var emailTaken bool
			if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM users WHERE email <> '' AND LOWER(email) = ?)", email).Scan(&emailTaken).Error; err != nil {
				return err
			}
			if emailTaken {
				return fault.Conflict(EmailTaken)
			}
			user.Email = email
			user.EmailVerifiedAt = &now
		}

		if err := tx.Create(&user).Error; err != nil {
			if db.IsUniqueViolation(err) {
				// 并发注册或绑定邮箱在预检查之后占用同一唯一键时由唯一索引兜底
				if strings.Contains(err.Error(), "uniq_users_email_lower") {
					return fault.Conflict(EmailTaken)
				}
				return fault.Conflict(UsernameTaken)
			}
			return err
		}
		for _, hook := range registerHooks {
			if err := hook(tx, &user); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if user.Email != "" && db.Redis != nil {
		db.Redis.Del(ctx, registerCodeKey(user.Email))
	}

	if user.IsAdmin {
		logger.InfoF(ctx, "[Register] first user %d %s registered as admin", user.ID, user.Username)
	}
	return &user, nil
}

// doChangePassword 修改密码, 未设置过密码(仅第三方登录)的用户无需提供原密码
func doChangePassword(ctx context.Context, user *User, oldPassword, newPassword string) error {
	if user.HasPassword() {
		if err := comparePassword(user.PasswordHash, oldPassword); err != nil {
			return fault.Invalid(WrongPassword)
		}
	}
	return UpdateUserPassword(ctx, user.ID, newPassword)
}

// UpdateUserPassword 校验并设置用户的新密码, 不核对原密码, 需要核对时由调用方先核对
func UpdateUserPassword(ctx context.Context, userID uint64, password string) error {
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx := db.DB(ctx).Model(&User{}).Where("id = ?", userID).Update("password_hash", hash)
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected == 0 {
		return fault.NotFound(UserNotFound)
	}
	InvalidateUserCache(ctx, userID)
	return nil
}

// trackSession 记录用户的 session ID, 集合有效期与 session 一致
func trackSession(ctx context.Context, userID uint64, sessionID string) error {
	key := userSessionsKey(userID)
	pipe := db.Redis.TxPipeline()
	pipe.SAdd(ctx, key, sessionID)
	pipe.Expire(ctx, key, time.Duration(config.Config.App.SessionAge)*time.Second)
	_, err := pipe.Exec(ctx)
	return err
}

// untrackSession 移除用户的某个 session ID(登出时调用), 并通知长连接即时断开
func untrackSession(ctx context.Context, userID uint64, sessionID string) error {
	if err := db.Redis.SRem(ctx, userSessionsKey(userID), sessionID).Err(); err != nil {
		return err
	}
	notifySessionRevoked(ctx, userID, sessionID, "")
	return nil
}

// RevokeUserSessions 让用户的 session 全部失效, keepSessionID 非空时保留该 session(当前设备)
func RevokeUserSessions(ctx context.Context, userID uint64, keepSessionID string) error {
	key := userSessionsKey(userID)
	sessionIDs, err := db.Redis.SMembers(ctx, key).Result()
	if err != nil {
		return err
	}

	pipe := db.Redis.TxPipeline()
	for _, sessionID := range sessionIDs {
		if sessionID == keepSessionID {
			continue
		}
		pipe.Del(ctx, SessionKeyPrefix+sessionID)
		pipe.SRem(ctx, key, sessionID)
	}
	if pipe.Len() > 0 {
		if _, err = pipe.Exec(ctx); err != nil {
			return err
		}
	}
	notifySessionRevoked(ctx, userID, "", keepSessionID)
	return nil
}

// IsSessionActive session 是否仍然有效: 没有过期, 也没有因登出、改密码、封禁或停用被移除
func IsSessionActive(ctx context.Context, userID uint64, sessionID string) (bool, error) {
	pipe := db.Redis.Pipeline()
	tracked := pipe.SIsMember(ctx, userSessionsKey(userID), sessionID)
	exists := pipe.Exists(ctx, SessionKeyPrefix+sessionID)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return tracked.Val() && exists.Val() > 0, nil
}

// normalizeEmail 校验并规范化邮箱, 并按设置检查别名地址和邮箱后缀
func normalizeEmail(authSettings *settings.AuthSettings, rawEmail string) (string, error) {
	email, err := mail.NormalizeAddress(rawEmail)
	// 不接受 name@[1.2.3.4] 这样的地址, 它没有后缀, 会绕过邮箱后缀的黑名单
	if err != nil || strings.Contains(email, "[") {
		return "", fault.Invalid(EmailInvalid)
	}
	if authSettings.BlockEmailAlias && mail.IsAlias(email) {
		return "", fault.Invalid(EmailAliasBlocked)
	}
	switch listed := mail.InDomains(email, authSettings.EmailDomains); {
	case authSettings.EmailDomainMode == settings.EmailDomainAllow && !listed,
		authSettings.EmailDomainMode == settings.EmailDomainDeny && listed:
		return "", fault.Invalid(EmailDomainBlocked)
	}
	return email, nil
}

// sendEmailCode 生成验证码存入 key 并发到邮箱, cooldownKey 用于发送冷却
func sendEmailCode(ctx context.Context, key, cooldownKey, email string) error {
	site, err := settings.Site.Get(ctx)
	if err != nil {
		return err
	}

	// 发送冷却
	ok, err := db.Redis.SetNX(ctx, cooldownKey, 1, emailCodeCooldown).Result()
	if err != nil {
		return err
	}
	if !ok {
		return fault.TooFrequent(CodeTooFrequent)
	}

	code, err := generateEmailCode()
	if err != nil {
		return err
	}
	pipe := db.Redis.TxPipeline()
	pipe.Del(ctx, key)
	pipe.HSet(ctx, key, "email", email, "code", code, "attempts", 0)
	pipe.Expire(ctx, key, emailCodeTTL)
	if _, err = pipe.Exec(ctx); err != nil {
		return err
	}

	subject := fmt.Sprintf("%s 邮箱验证码", site.Name)
	body := fmt.Sprintf("您的验证码是 %s, %d 分钟内有效。\n如非本人操作, 请忽略此邮件。", code, int(emailCodeTTL.Minutes()))
	if err = mail.Send(ctx, email, subject, body); err != nil {
		logger.ErrorF(ctx, "[EmailCode] send to %s failed: %v", email, err)
		db.Redis.Del(ctx, key, cooldownKey)
		return fault.Unavailable(MailUnavailable)
	}
	return nil
}

// doSendEmailCode 向待绑定的邮箱发送验证码
//
// 邮箱在验证通过前只暂存在 Redis, 不写入 users 表,
// 避免他人先填写你的邮箱占住唯一索引。
func doSendEmailCode(ctx context.Context, userID uint64, rawEmail string) error {
	authSettings, err := settings.Auth.Get(ctx)
	if err != nil {
		return err
	}
	email, err := normalizeEmail(authSettings, rawEmail)
	if err != nil {
		return err
	}

	// 邮箱已被其他用户绑定
	var count int64
	if err = db.DB(ctx).Model(&User{}).
		Where("email <> '' AND LOWER(email) = ? AND id <> ?", email, userID).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return fault.Conflict(EmailTaken)
	}
	return sendEmailCode(ctx, emailCodeKey(userID), emailCodeCooldownKey(userID), email)
}

// doSendRegisterCode 向注册用的邮箱发送验证码, 只在开启注册时验证邮箱后可用
//
// 注册前还没有用户, 验证码和发送冷却都按邮箱存放。
func doSendRegisterCode(ctx context.Context, rawEmail string) error {
	authSettings, err := settings.Auth.Get(ctx)
	if err != nil {
		return err
	}
	if !authSettings.RegisterEnabled {
		return fault.Forbidden(RegisterClosed)
	}
	if !authSettings.RegisterEmailRequired {
		return fault.Invalid(EmailNotRequired)
	}
	email, err := normalizeEmail(authSettings, rawEmail)
	if err != nil {
		return err
	}

	var count int64
	if err = db.DB(ctx).Model(&User{}).Where("email <> '' AND LOWER(email) = ?", email).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return fault.Conflict(EmailTaken)
	}
	return sendEmailCode(ctx, registerCodeKey(email), registerCodeCooldownKey(email), email)
}

// verifyRegisterCode 校验注册验证码
//
// 只有验证码错误才计入尝试次数, 用户名被占用等原因注册失败后可以用同一个验证码重试; 注册成功后由调用方删除。
func verifyRegisterCode(ctx context.Context, email, code string) error {
	key := registerCodeKey(email)
	stored, err := db.Redis.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	if stored["code"] == "" {
		return fault.Invalid(CodeInvalid)
	}
	if subtle.ConstantTimeCompare([]byte(stored["code"]), []byte(strings.TrimSpace(code))) == 1 {
		return nil
	}
	// 超过尝试次数直接作废, 防止暴力枚举 6 位验证码
	attempts, err := db.Redis.HIncrBy(ctx, key, "attempts", 1).Result()
	if err != nil {
		return err
	}
	if attempts >= emailCodeMaxAttempts {
		db.Redis.Del(ctx, key)
	}
	return fault.Invalid(CodeInvalid)
}

// doVerifyEmail 校验验证码, 通过后把邮箱写入 users 并标记已验证
func doVerifyEmail(ctx context.Context, userID uint64, rawEmail, code string) error {
	email, err := mail.NormalizeAddress(rawEmail)
	if err != nil {
		return fault.Invalid(EmailInvalid)
	}

	key := emailCodeKey(userID)
	stored, err := db.Redis.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	if stored["code"] == "" {
		return fault.Invalid(CodeInvalid)
	}
	// 超过尝试次数直接作废, 防止暴力枚举 6 位验证码
	attempts, err := db.Redis.HIncrBy(ctx, key, "attempts", 1).Result()
	if err != nil {
		return err
	}
	if attempts > emailCodeMaxAttempts {
		db.Redis.Del(ctx, key)
		return fault.Invalid(CodeInvalid)
	}
	if stored["email"] != email || subtle.ConstantTimeCompare([]byte(stored["code"]), []byte(strings.TrimSpace(code))) != 1 {
		return fault.Invalid(CodeInvalid)
	}

	if err = db.DB(ctx).Model(&User{}).Where("id = ?", userID).
		Updates(map[string]interface{}{"email": email, "email_verified_at": time.Now()}).Error; err != nil {
		if db.IsUniqueViolation(err) {
			return fault.Conflict(EmailTaken)
		}
		return err
	}
	db.Redis.Del(ctx, key)
	InvalidateUserCache(ctx, userID)
	return nil
}

// ProfileChanges 资料修改的操作日志内容, 只记录本次传入的字段
func ProfileChanges(nickname, avatarURL *string) map[string]interface{} {
	changes := map[string]interface{}{}
	if nickname != nil {
		changes["nickname"] = *nickname
	}
	if avatarURL != nil {
		changes["avatar_url"] = *avatarURL
	}
	return changes
}

// UpdateUserProfile 更新用户资料, 字段为 nil 表示不修改; 用户名注册后不能修改, 管理员也不能
func UpdateUserProfile(ctx context.Context, userID uint64, nickname, avatarURL *string) (*User, error) {
	values := map[string]interface{}{}
	if nickname != nil {
		*nickname = strings.TrimSpace(*nickname)
		if err := validateNickname(*nickname); err != nil {
			return nil, err
		}
		values["nickname"] = *nickname
	}
	if avatarURL != nil {
		*avatarURL = strings.TrimSpace(*avatarURL)
		if err := validateAvatarURL(*avatarURL); err != nil {
			return nil, err
		}
		values["avatar_url"] = *avatarURL
	}

	var user User
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := user.Exact(tx, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound(UserNotFound)
			}
			return err
		}
		if len(values) == 0 {
			return nil
		}
		return tx.Model(&user).Updates(values).Error
	})
	if err != nil {
		return nil, err
	}
	if len(values) > 0 {
		InvalidateUserCache(ctx, userID)
	}
	return &user, nil
}
