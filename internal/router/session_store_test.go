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
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"
)

type ctxTraceKey struct{}

type fakeSessionRedis struct {
	data     map[string][]byte
	ttls     map[string]time.Duration
	getCalls int
	setCalls int
	delCalls int
	lastCtx  context.Context
}

func newFakeSessionRedis() *fakeSessionRedis {
	return &fakeSessionRedis{
		data: make(map[string][]byte),
		ttls: make(map[string]time.Duration),
	}
}

func (f *fakeSessionRedis) Get(ctx context.Context, key string) *goredis.StringCmd {
	f.getCalls++
	f.lastCtx = ctx
	val, ok := f.data[key]
	if !ok {
		return goredis.NewStringResult("", goredis.Nil)
	}
	return goredis.NewStringResult(string(val), nil)
}

func (f *fakeSessionRedis) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *goredis.StatusCmd {
	f.setCalls++
	f.lastCtx = ctx
	switch v := value.(type) {
	case []byte:
		cp := make([]byte, len(v))
		copy(cp, v)
		f.data[key] = cp
	case string:
		f.data[key] = []byte(v)
	}
	f.ttls[key] = expiration
	return goredis.NewStatusResult("OK", nil)
}

func (f *fakeSessionRedis) Del(ctx context.Context, keys ...string) *goredis.IntCmd {
	f.delCalls++
	f.lastCtx = ctx
	var deleted int64
	for _, k := range keys {
		if _, ok := f.data[k]; ok {
			delete(f.data, k)
			delete(f.ttls, k)
			deleted++
		}
	}
	return goredis.NewIntResult(deleted, nil)
}

func TestRedisSessionStore_SaveLoadAndDelete(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := newFakeSessionRedis()

	store, err := newRedisSessionStore(fake, auth.SessionKeyPrefix, []byte("test-secret-key-32-bytes-long!!!"))
	if err != nil {
		t.Fatalf("newRedisSessionStore failed: %v", err)
	}
	store.Options(sessions.Options{
		Path:     "/",
		MaxAge:   86400,
		HttpOnly: true,
	})

	r := gin.New()
	r.Use(sessions.Sessions("test_sid", store))

	var savedSessionID string
	r.POST("/login", func(c *gin.Context) {
		s := sessions.Default(c)
		s.Set(auth.UserIDKey, uint64(42))
		s.Set(auth.UserNameKey, "alice")
		s.Set(auth.UserStampKey, int64(1700000000123456))
		if err := s.Save(); err != nil {
			t.Errorf("save failed: %v", err)
		}
		savedSessionID = s.ID()
		c.Status(http.StatusOK)
	})
	r.GET("/me", func(c *gin.Context) {
		s := sessions.Default(c)
		if got := auth.GetUserIDFromSession(s); got != 42 {
			t.Errorf("user_id = %d, want 42", got)
		}
		if got, _ := s.Get(auth.UserNameKey).(string); got != "alice" {
			t.Errorf("username = %q, want alice", got)
		}
		if got, _ := s.Get(auth.UserStampKey).(int64); got != 1700000000123456 {
			t.Errorf("user_stamp = %d, want 1700000000123456", got)
		}
		c.Status(http.StatusOK)
	})
	r.POST("/expire", func(c *gin.Context) {
		s := sessions.Default(c)
		s.Options(sessions.Options{Path: "/", MaxAge: -1})
		if err := s.Save(); err != nil {
			t.Errorf("expire save failed: %v", err)
		}
		c.Status(http.StatusOK)
	})

	// 1. 登录写入会话
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "/login", nil)
	req1 = req1.WithContext(context.WithValue(req1.Context(), ctxTraceKey{}, "trace-login"))
	r.ServeHTTP(w1, req1)

	if savedSessionID == "" {
		t.Fatal("expected non-empty session ID after login")
	}
	redisKey := auth.SessionKeyPrefix + savedSessionID
	if _, ok := fake.data[redisKey]; !ok {
		t.Fatalf("expected redis key %q to exist", redisKey)
	}
	if fake.ttls[redisKey] != 86400*time.Second {
		t.Fatalf("ttl = %v, want %v", fake.ttls[redisKey], 86400*time.Second)
	}
	if fake.lastCtx.Value(ctxTraceKey{}) != "trace-login" {
		t.Fatalf("expected request context to propagate to redis Set")
	}
	cookies := w1.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "test_sid" {
		t.Fatalf("unexpected cookies: %+v", cookies)
	}

	// 2. 携带 Cookie 读取会话, 应仅执行 1 次 GET 且透传请求上下文
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/me", nil)
	req2 = req2.WithContext(context.WithValue(req2.Context(), ctxTraceKey{}, "trace-me"))
	req2.AddCookie(cookies[0])
	r.ServeHTTP(w2, req2)

	if fake.getCalls != 1 {
		t.Fatalf("getCalls = %d, want 1", fake.getCalls)
	}
	if fake.lastCtx.Value(ctxTraceKey{}) != "trace-me" {
		t.Fatalf("expected request context to propagate to redis Get")
	}

	// 3. MaxAge <= 0 删除 Redis 会话并下发失效 Cookie
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/expire", nil)
	req3.AddCookie(cookies[0])
	r.ServeHTTP(w3, req3)

	if fake.delCalls != 1 {
		t.Fatalf("delCalls = %d, want 1", fake.delCalls)
	}
	if _, ok := fake.data[redisKey]; ok {
		t.Fatalf("expected redis key %q to be deleted", redisKey)
	}
	expiredCookies := w3.Result().Cookies()
	if len(expiredCookies) != 1 || expiredCookies[0].MaxAge != -1 || expiredCookies[0].Value != "" {
		t.Fatalf("unexpected expired cookies: %+v", expiredCookies)
	}
}

func TestRedisSessionStore_RevokedSessionGeneratesFreshID(t *testing.T) {
	fake := newFakeSessionRedis()
	store, err := newRedisSessionStore(fake, auth.SessionKeyPrefix, []byte("test-secret-key-32-bytes-long!!!"))
	if err != nil {
		t.Fatalf("newRedisSessionStore failed: %v", err)
	}
	store.Options(sessions.Options{Path: "/", MaxAge: 3600})

	// 创建初始会话
	req1 := httptest.NewRequest(http.MethodPost, "/login", nil)
	w1 := httptest.NewRecorder()
	s1, err := store.New(req1, "sid")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	s1.Values["user_id"] = uint64(7)
	if err := store.Save(req1, w1, s1); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	oldID := s1.ID
	cookie := w1.Result().Cookies()[0]

	// 模拟 RevokeUserSessions 直接从 Redis 删除该 key
	delete(fake.data, auth.SessionKeyPrefix+oldID)

	// 携带已撤销的 Cookie 访问应视为新会话且清空旧 ID
	req2 := httptest.NewRequest(http.MethodPost, "/login", nil)
	req2.AddCookie(cookie)
	s2, err := store.New(req2, "sid")
	if err != nil {
		t.Fatalf("New on revoked cookie returned error: %v", err)
	}
	if !s2.IsNew {
		t.Fatal("expected IsNew=true for revoked session")
	}
	if s2.ID != "" {
		t.Fatalf("expected empty session ID after revocation, got %q", s2.ID)
	}

	// 重新登录保存时应生成全新 ID
	w2 := httptest.NewRecorder()
	s2.Values["user_id"] = uint64(7)
	if err := store.Save(req2, w2, s2); err != nil {
		t.Fatalf("Save after revocation failed: %v", err)
	}
	if s2.ID == "" || s2.ID == oldID {
		t.Fatalf("expected fresh session ID different from %q, got %q", oldID, s2.ID)
	}
}

func TestRedisSessionStore_EdgeCases(t *testing.T) {
	if _, err := newRedisSessionStore(nil, "", []byte("secret")); err == nil {
		t.Fatal("expected error for nil redis client")
	}
	fake := newFakeSessionRedis()
	if _, err := newRedisSessionStore(fake, ""); err == nil {
		t.Fatal("expected error for empty key pairs")
	}

	store, err := newRedisSessionStore(fake, "", []byte("secret"))
	if err != nil {
		t.Fatalf("newRedisSessionStore failed: %v", err)
	}
	if store.keyPrefix != auth.SessionKeyPrefix {
		t.Fatalf("default keyPrefix = %q, want %q", store.keyPrefix, auth.SessionKeyPrefix)
	}

	// 篡改 Cookie 不应访问 Redis
	reqTampered := httptest.NewRequest(http.MethodGet, "/", nil)
	reqTampered.AddCookie(&http.Cookie{Name: "sid", Value: "tampered-cookie-value"})
	s, err := store.New(reqTampered, "sid")
	if err == nil || !s.IsNew {
		t.Fatalf("expected decode error and IsNew=true, got err=%v isNew=%v", err, s.IsNew)
	}
	if fake.getCalls != 0 {
		t.Fatalf("expected 0 redis GET calls on tampered cookie, got %d", fake.getCalls)
	}

	// 超大 Value 拒绝写入 Redis
	reqBig := httptest.NewRequest(http.MethodPost, "/", nil)
	wBig := httptest.NewRecorder()
	sBig, _ := store.New(reqBig, "sid")
	sBig.Values["blob"] = strings.Repeat("x", defaultSessionMaxLength+128)
	if err := store.Save(reqBig, wBig, sBig); err == nil {
		t.Fatal("expected error when session value exceeds maxLength")
	}
	if fake.setCalls != 0 {
		t.Fatalf("expected 0 redis SET calls when value too big, got %d", fake.setCalls)
	}
}

func TestRedisSessionStore_CookieSecurityAttributes(t *testing.T) {
	fake := newFakeSessionRedis()
	store, err := newRedisSessionStore(fake, auth.SessionKeyPrefix, []byte("test-secret-key-32-bytes-long!!!"))
	if err != nil {
		t.Fatalf("newRedisSessionStore failed: %v", err)
	}

	// 默认选项应安全优先启用 Secure 与 HttpOnly
	if !store.options.Secure || !store.options.HttpOnly {
		t.Fatalf("default options should enable Secure and HttpOnly, got %+v", store.options)
	}

	// 未开启 session_secure 时: 明文 HTTP 遵循配置, 但 TLS 请求强制启用 Secure
	store.Options(sessions.Options{
		Path:     "/",
		Domain:   "example.com",
		MaxAge:   3600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	reqPlain := httptest.NewRequest(http.MethodPost, "http://example.com/login", nil)
	wPlain := httptest.NewRecorder()
	sPlain, _ := store.New(reqPlain, "sid")
	sPlain.Values["uid"] = uint64(1)
	if err := store.Save(reqPlain, wPlain, sPlain); err != nil {
		t.Fatalf("Save plain failed: %v", err)
	}
	cPlain := wPlain.Result().Cookies()[0]
	if cPlain.Secure || !cPlain.HttpOnly || cPlain.SameSite != http.SameSiteLaxMode || cPlain.Domain != "example.com" {
		t.Fatalf("unexpected plain cookie attrs: %+v", cPlain)
	}

	reqTLS := httptest.NewRequest(http.MethodPost, "https://example.com/login", nil)
	reqTLS.TLS = &tls.ConnectionState{}
	wTLS := httptest.NewRecorder()
	sTLS, _ := store.New(reqTLS, "sid")
	sTLS.Values["uid"] = uint64(2)
	if err := store.Save(reqTLS, wTLS, sTLS); err != nil {
		t.Fatalf("Save TLS failed: %v", err)
	}
	cTLS := wTLS.Result().Cookies()[0]
	if !cTLS.Secure {
		t.Fatalf("expected Secure=true on TLS request, got %+v", cTLS)
	}

	// 显式开启 session_secure 时(例如反向代理终止 TLS), 即使 r.TLS 为空也下发 Secure=true
	store.Options(sessions.Options{
		Path:     "/",
		MaxAge:   3600,
		HttpOnly: true,
		Secure:   true,
	})
	wProxy := httptest.NewRecorder()
	sProxy, _ := store.New(reqPlain, "sid")
	sProxy.Values["uid"] = uint64(3)
	if err := store.Save(reqPlain, wProxy, sProxy); err != nil {
		t.Fatalf("Save proxy failed: %v", err)
	}
	if !wProxy.Result().Cookies()[0].Secure {
		t.Fatal("expected Secure=true when configured behind TLS proxy")
	}
}
