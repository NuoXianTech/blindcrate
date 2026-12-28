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
	"strconv"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

// GetUserIDFromSession 从 session 中获取用户 ID, 未登录返回 0
func GetUserIDFromSession(s sessions.Session) uint64 {
	userID, ok := s.Get(UserIDKey).(uint64)
	if !ok {
		return 0
	}
	return userID
}

// GetUserIDFromContext 从当前请求的 session 中获取用户 ID, 未登录返回 0
func GetUserIDFromContext(c *gin.Context) uint64 {
	session := sessions.Default(c)
	return GetUserIDFromSession(session)
}

// sessionStamp 账号的标识: 注册时间, 精确到微秒(数据库保存的精度)
//
// session 存在 Redis, 用户存在数据库。数据库重建、恢复备份或换库而 Redis 没有清空时,
// 新注册的账号会用到旧账号的 ID, 只按 ID 认人的话旧 session 会直接进入新账号。
// ID 相同的两个账号注册时间不同, 所以登录时把它写入 session, 之后每次请求都核对。
func sessionStamp(user *User) int64 {
	return user.CreatedAt.UnixMicro()
}

// setSessionUser 把登录的用户写入 session, 调用方负责保存
func setSessionUser(s sessions.Session, user *User) {
	s.Set(UserIDKey, user.ID)
	s.Set(UserNameKey, user.Username)
	s.Set(UserStampKey, sessionStamp(user))
}

// sessionMatchesUser session 是不是登录这个账号时建立的; 没有账号标识的旧 session 也不算
func sessionMatchesUser(s sessions.Session, user *User) bool {
	stamp, ok := s.Get(UserStampKey).(int64)
	return ok && stamp == sessionStamp(user)
}

// GetUserFromContext 从Context中获取User对象
func GetUserFromContext(c *gin.Context) (*User, bool) {
	user, exists := c.Get(UserObjKey)
	if !exists {
		return nil, false
	}
	u, ok := user.(*User)
	return u, ok
}

// CurrentUser 当前登录的用户, 只能在 LoginRequired 之后的接口中调用
//
// 没有用户说明接口没有注册在需要登录的分组下, 属于代码错误, 直接 panic, 由 Recovery 返回 500。
func CurrentUser(c *gin.Context) *User {
	user, ok := GetUserFromContext(c)
	if !ok {
		panic("auth: CurrentUser called outside LoginRequired")
	}
	return user
}

// SetUserToContext 将User对象存储到Context中
func SetUserToContext(c *gin.Context, user *User) {
	c.Set(UserObjKey, user)
}

// userSessionsKey 用户 session ID 集合的 key
func userSessionsKey(userID uint64) string {
	return userSessionsKeyPrefix + strconv.FormatUint(userID, 10)
}
