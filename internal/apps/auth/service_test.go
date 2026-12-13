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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/gin-gonic/gin"
)

func TestCheckRegistrationPolicy(t *testing.T) {
	cases := []struct {
		name     string
		settings settings.AuthSettings
		hasUser  bool
		email    string
		wantErr  string
	}{
		{
			name:     "first user allowed when register closed and email required",
			settings: settings.AuthSettings{RegisterEnabled: false, RegisterEmailRequired: true},
			hasUser:  false,
			email:    "",
			wantErr:  "",
		},
		{
			name:     "subsequent user blocked when register closed",
			settings: settings.AuthSettings{RegisterEnabled: false, RegisterEmailRequired: false},
			hasUser:  true,
			email:    "",
			wantErr:  RegisterClosed,
		},
		{
			name:     "subsequent user requires email when email required",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: true},
			hasUser:  true,
			email:    "",
			wantErr:  EmailRequired,
		},
		{
			name:     "subsequent user allowed with email",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: true},
			hasUser:  true,
			email:    "player@example.com",
			wantErr:  "",
		},
		{
			name:     "subsequent user allowed without email when optional",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: false},
			hasUser:  true,
			email:    "",
			wantErr:  "",
		},
	}

	for _, c := range cases {
		err := checkRegistrationPolicy(&c.settings, c.hasUser, c.email)
		if c.wantErr == "" {
			if err != nil {
				t.Errorf("%s: got err %v, want nil", c.name, err)
			}
			continue
		}
		if err == nil || err.Error() != c.wantErr {
			t.Errorf("%s: got err %v, want %q", c.name, err, c.wantErr)
		}
	}
}

func TestCloneUserAndUserInfoContextReuse(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	orig := User{
		ID:              42,
		Username:        "alice",
		Nickname:        "Alice",
		Email:           "alice@example.com",
		EmailVerifiedAt: &now,
		BannedUntil:     &now,
		LastLoginAt:     &now,
		IsDisabled:      false,
	}

	cloned := cloneUser(orig)
	later := now.Add(time.Hour)
	*cloned.BannedUntil = later
	if !orig.BannedUntil.Equal(now) {
		t.Fatalf("cloneUser shared BannedUntil pointer: orig=%v", orig.BannedUntil)
	}

	// UserInfo 应直接复用 LoginRequired 写入的上下文用户, 无需再次查询数据库
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	SetUserToContext(c, &orig)

	UserInfo(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			ID       uint64 `json:"id"`
			Username string `json:"username"`
			Nickname string `json:"nickname"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Data.ID != orig.ID || resp.Data.Username != orig.Username || resp.Data.Nickname != orig.Nickname {
		t.Fatalf("unexpected UserInfo payload: %+v", resp.Data)
	}
}

func TestSessionRevokeHooks(t *testing.T) {
	sessionRevokeHooksMu.Lock()
	saved := append([]SessionRevokeHook(nil), sessionRevokeHooks...)
	sessionRevokeHooks = nil
	sessionRevokeHooksMu.Unlock()
	t.Cleanup(func() {
		sessionRevokeHooksMu.Lock()
		sessionRevokeHooks = saved
		sessionRevokeHooksMu.Unlock()
	})

	type call struct {
		userID        uint64
		sessionID     string
		keepSessionID string
	}
	var got []call
	OnSessionRevoke(nil)
	OnSessionRevoke(func(ctx context.Context, userID uint64, sessionID, keepSessionID string) {
		got = append(got, call{userID: userID, sessionID: sessionID, keepSessionID: keepSessionID})
	})

	notifySessionRevoked(context.Background(), 42, "sess-1", "")
	notifySessionRevoked(context.Background(), 42, "", "sess-keep")

	if len(got) != 2 {
		t.Fatalf("got %d hook calls, want 2", len(got))
	}
	if got[0] != (call{userID: 42, sessionID: "sess-1"}) {
		t.Fatalf("first call = %+v", got[0])
	}
	if got[1] != (call{userID: 42, keepSessionID: "sess-keep"}) {
		t.Fatalf("second call = %+v", got[1])
	}
}
