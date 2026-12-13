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

package router

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/gob"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/gin-contrib/sessions"
	"github.com/gorilla/securecookie"
	gsessions "github.com/gorilla/sessions"
	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultSessionCookieMaxAge = 86400 * 30
	defaultSessionTTLSeconds   = 60 * 20
	defaultSessionMaxLength    = 4096
	sessionIDRandomBytes       = 32
)

// sessionRedisClient 会话存储依赖的最小 Redis 接口, 由 db.Redis 直接满足
type sessionRedisClient interface {
	Get(ctx context.Context, key string) *goredis.StringCmd
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *goredis.StatusCmd
	Del(ctx context.Context, keys ...string) *goredis.IntCmd
}

// redisSessionStore 复用 go-redis 连接池的 gin-contrib/sessions.Store 实现
//
// 相比 boj/redistore: 复用全局 db.Redis 连接池与 OTel 链路追踪、取消每请求前无条件 PING,
// 且保持与 redistore 相同的 key 前缀、securecookie 签名格式和 gob 序列化格式。
type redisSessionStore struct {
	client        sessionRedisClient
	codecs        []securecookie.Codec
	options       *gsessions.Options
	keyPrefix     string
	defaultMaxAge int
	maxLength     int
}

// newRedisSessionStore 创建基于 go-redis 的会话存储
func newRedisSessionStore(client sessionRedisClient, keyPrefix string, keyPairs ...[]byte) (*redisSessionStore, error) {
	if client == nil {
		return nil, errors.New("session store: redis client is nil")
	}
	if len(keyPairs) == 0 {
		return nil, errors.New("session store: at least one key pair is required")
	}
	if keyPrefix == "" {
		keyPrefix = auth.SessionKeyPrefix
	}
	return &redisSessionStore{
		client: client,
		codecs: securecookie.CodecsFromPairs(keyPairs...),
		options: &gsessions.Options{
			Path:     "/",
			MaxAge:   defaultSessionCookieMaxAge,
			HttpOnly: true,
			Secure:   true,
		},
		keyPrefix:     keyPrefix,
		defaultMaxAge: defaultSessionTTLSeconds,
		maxLength:     defaultSessionMaxLength,
	}, nil
}

// Options 设置默认会话 Cookie 选项, 并同步更新 securecookie 的时间戳有效期
func (s *redisSessionStore) Options(options sessions.Options) {
	s.options = options.ToGorillaOptions()
	if s.options.MaxAge >= 0 {
		for _, codec := range s.codecs {
			if sc, ok := codec.(*securecookie.SecureCookie); ok {
				sc.MaxAge(s.options.MaxAge)
			}
		}
	}
}

// Get 返回请求关联的 session, 未加载时通过 Registry 调用 New 加载
func (s *redisSessionStore) Get(r *http.Request, name string) (*gsessions.Session, error) {
	return gsessions.GetRegistry(r).Get(s, name)
}

// New 根据请求 Cookie 加载或新建一个 session
func (s *redisSessionStore) New(r *http.Request, name string) (*gsessions.Session, error) {
	session := gsessions.NewSession(s, name)
	options := *s.options
	session.Options = &options
	session.IsNew = true

	cookie, err := r.Cookie(name)
	if err != nil {
		return session, nil
	}
	if err = securecookie.DecodeMulti(name, cookie.Value, &session.ID, s.codecs...); err != nil {
		return session, err
	}
	if session.ID == "" {
		return session, nil
	}

	ok, err := s.load(r.Context(), session)
	if err != nil {
		return session, err
	}
	if !ok {
		// 会话已过期或被主动踢下线, 清空旧 ID 避免下次登录复用已失效的会话 ID
		session.ID = ""
		return session, nil
	}
	session.IsNew = false
	return session, nil
}

// Save 保存或删除会话并写回响应 Cookie
func (s *redisSessionStore) Save(r *http.Request, w http.ResponseWriter, session *gsessions.Session) error {
	if session.Options == nil {
		cp := *s.options
		session.Options = &cp
	}
	if session.Options.MaxAge <= 0 {
		if session.ID != "" {
			if err := s.delete(r.Context(), session); err != nil {
				return err
			}
		}
		writeSessionCookie(w, r, session.Name(), "", session.Options)
		return nil
	}

	if session.ID == "" {
		id, err := generateSessionID()
		if err != nil {
			return err
		}
		session.ID = id
	}
	if err := s.save(r.Context(), session); err != nil {
		return err
	}
	encoded, err := securecookie.EncodeMulti(session.Name(), session.ID, s.codecs...)
	if err != nil {
		return err
	}
	writeSessionCookie(w, r, session.Name(), encoded, session.Options)
	return nil
}

// writeSessionCookie 按会话选项构造并写回 Cookie, 显式传递 Secure/HttpOnly 并在 TLS 请求下强制启用 Secure
func writeSessionCookie(w http.ResponseWriter, r *http.Request, name, value string, options *gsessions.Options) {
	cookie := &http.Cookie{
		Name:        name,
		Value:       value,
		Path:        options.Path,
		Domain:      options.Domain,
		MaxAge:      options.MaxAge,
		Secure:      options.Secure || (r != nil && r.TLS != nil),
		HttpOnly:    options.HttpOnly,
		Partitioned: options.Partitioned,
		SameSite:    options.SameSite,
	}
	if options.MaxAge > 0 {
		cookie.Expires = time.Now().Add(time.Duration(options.MaxAge) * time.Second)
	} else if options.MaxAge < 0 {
		// 设为过去时间以兼容不识别 Max-Age 的旧客户端
		cookie.Expires = time.Unix(1, 0)
	}
	http.SetCookie(w, cookie)
}

// save 将 session.Values 编码后写入 Redis
func (s *redisSessionStore) save(ctx context.Context, session *gsessions.Session) error {
	data, err := encodeSessionValues(session.Values)
	if err != nil {
		return err
	}
	if s.maxLength > 0 && len(data) > s.maxLength {
		return errors.New("session store: the value to store is too big")
	}
	age := session.Options.MaxAge
	if age == 0 {
		age = s.defaultMaxAge
	}
	return s.client.Set(ctx, s.keyPrefix+session.ID, data, time.Duration(age)*time.Second).Err()
}

// load 从 Redis 读取并反序列化 session.Values, key 不存在时返回 (false, nil)
func (s *redisSessionStore) load(ctx context.Context, session *gsessions.Session) (bool, error) {
	data, err := s.client.Get(ctx, s.keyPrefix+session.ID).Bytes()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return false, nil
		}
		return false, err
	}
	if err = decodeSessionValues(data, session); err != nil {
		return false, err
	}
	return true, nil
}

// delete 从 Redis 删除会话 key
func (s *redisSessionStore) delete(ctx context.Context, session *gsessions.Session) error {
	return s.client.Del(ctx, s.keyPrefix+session.ID).Err()
}

// generateSessionID 生成 256 位随机的字母数字会话 ID
func generateSessionID() (string, error) {
	raw := securecookie.GenerateRandomKey(sessionIDRandomBytes)
	if raw == nil {
		return "", errors.New("session store: failed to generate random session id")
	}
	return strings.TrimRight(base32.StdEncoding.EncodeToString(raw), "="), nil
}

// encodeSessionValues 使用 gob 编码 session.Values, 与 redistore 默认格式兼容
func encodeSessionValues(values map[interface{}]interface{}) ([]byte, error) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(values); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// decodeSessionValues 使用 gob 反序列化 session.Values
func decodeSessionValues(data []byte, session *gsessions.Session) error {
	return gob.NewDecoder(bytes.NewReader(data)).Decode(&session.Values)
}
