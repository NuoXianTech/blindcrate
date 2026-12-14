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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
)

func TestClaimable(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	chip := reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "chip", Amount: 100}}}
	cases := []struct {
		name string
		mail Mail
		want bool
	}{
		{"unclaimed", Mail{Attachments: chip, ExpiresAt: now.Add(time.Hour)}, true},
		{"no attachments", Mail{ExpiresAt: now.Add(time.Hour)}, false},
		{"claimed", Mail{Attachments: chip, ClaimedAt: &now, ExpiresAt: now.Add(time.Hour)}, false},
		{"at expiry", Mail{Attachments: chip, ExpiresAt: now}, false},
	}
	for _, c := range cases {
		if got := c.mail.Claimable(now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// TestValidateLetter 只校验不需要查库的部分, 附件为空时不查库
func TestValidateLetter(t *testing.T) {
	l := Letter{Sender: "  ", Title: "  维护补偿 ", Content: " 感谢耐心等待 \n"}
	if err := ValidateLetter(nil, &l); err != nil {
		t.Fatalf("valid: got %v", err)
	}
	if l.Sender != defaultSender || l.Title != "维护补偿" || l.Content != "感谢耐心等待" {
		t.Errorf("trimmed: got %+v", l)
	}
	cases := []struct {
		name   string
		letter Letter
		want   string
	}{
		{"title empty", Letter{Title: " "}, TitleInvalid},
		{"title long", Letter{Title: strings.Repeat("补", maxTitle+1)}, TitleInvalid},
		{"sender long", Letter{Sender: strings.Repeat("系", maxSender+1), Title: "t"}, SenderInvalid},
		{"content long", Letter{Title: "t", Content: strings.Repeat("文", maxContent+1)}, ContentInvalid},
		{"attachment amount", Letter{Title: "t", Attachments: reward.Bundle{Items: []reward.ItemLine{{ItemID: 1, Quantity: 0}}}}, fmt.Sprintf(AttachmentInvalid, reward.AmountInvalid)},
	}
	for _, c := range cases {
		err := ValidateLetter(nil, &c.letter)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}
}

func TestExpiryRange(t *testing.T) {
	for _, days := range []int{-1, MaxExpireDays + 1} {
		if _, err := Expiry(t.Context(), days); err == nil || err.Error() != ExpireInvalid {
			t.Errorf("days %d: got %v, want %s", days, err, ExpireInvalid)
		}
	}
	got, err := Expiry(t.Context(), 7)
	if err != nil {
		t.Fatalf("7 days: got %v", err)
	}
	if d := time.Until(got); d < 7*24*time.Hour-time.Minute || d > 7*24*time.Hour {
		t.Errorf("7 days: got %s from now", d)
	}
}

func TestRegisterSource(t *testing.T) {
	for _, code := range []string{"", "Admin", "too_long_source_code", SourceAdmin} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("source %q: want panic", code)
				}
			}()
			RegisterSource(code, "label")
		}()
	}
}

func TestBroadcastLockKey(t *testing.T) {
	if got := BroadcastLockKey(42); got != "mailbox:broadcast:42" {
		t.Errorf("BroadcastLockKey(42) = %q, want %q", got, "mailbox:broadcast:42")
	}
}

func TestFilterEligibleBroadcasts(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	registeredAt := now.Add(-2 * time.Hour)
	revoked := now.Add(-time.Minute)
	beforeReg := registeredAt.Add(-time.Minute)
	equalReg := registeredAt
	afterReg := registeredAt.Add(time.Minute)

	all := []Broadcast{
		{ID: 1, ExpiresAt: now.Add(time.Hour)},                               // 覆盖新老用户
		{ID: 2, ExpiresAt: now.Add(time.Hour), RegisteredBefore: &afterReg},  // 覆盖该用户
		{ID: 3, ExpiresAt: now.Add(time.Hour), RegisteredBefore: &equalReg},  // 边界不包含
		{ID: 4, ExpiresAt: now.Add(time.Hour), RegisteredBefore: &beforeReg}, // 仅更早用户
		{ID: 5, ExpiresAt: now, RegisteredBefore: &afterReg},                 // 恰好过期
		{ID: 6, ExpiresAt: now.Add(time.Hour), RevokedAt: &revoked},          // 已撤回
	}
	got := filterEligibleBroadcasts(all, registeredAt, now)
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("filterEligibleBroadcasts: got %+v, want IDs [1 2]", got)
	}
}

func TestFilterUnexpandedBroadcasts(t *testing.T) {
	broadcasts := []Broadcast{{ID: 1}, {ID: 2}, {ID: 3}}

	if got := filterUnexpandedBroadcasts(broadcasts, nil); len(got) != 3 {
		t.Fatalf("empty expanded: got %d, want 3", len(got))
	}
	got := filterUnexpandedBroadcasts(broadcasts, []string{"1", "3"})
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("filtered: got %+v, want [ID=2]", got)
	}
}

func TestAttachmentFailureError(t *testing.T) {
	if err := attachmentFailureError(errors.New(item.ItemDisabled)); err == nil || err.Error() != AttachmentUnavailable {
		t.Errorf("unavailable: got %v, want %q", err, AttachmentUnavailable)
	}
	if err := attachmentFailureError(errors.New(wallet.AmountInvalid)); err == nil || err.Error() != AttachmentTooLarge {
		t.Errorf("too large: got %v, want %q", err, AttachmentTooLarge)
	}
	if err := attachmentFailureError(errors.New("connection reset")); err != nil {
		t.Errorf("non-attachment error: got %v, want nil", err)
	}
}

func TestBuildInsertMailBatchSQL(t *testing.T) {
	exp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	query, args, err := buildInsertMailBatchSQL([]Mail{
		{UserID: 1, Source: SourceAdmin, SourceID: "k1", Sender: "系统", Title: "标题1", Content: "内容1", ExpiresAt: exp},
		{UserID: 2, Source: SourceAdmin, SourceID: "k1", Sender: "系统", Title: "标题1", Content: "内容1", Attachments: reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "chip", Amount: 10}}}, ExpiresAt: exp},
	})
	if err != nil {
		t.Fatalf("buildInsertMailBatchSQL: %v", err)
	}
	if !strings.HasSuffix(query, "ON CONFLICT (source, source_id, user_id) DO NOTHING RETURNING user_id") {
		t.Errorf("unexpected suffix in SQL: %s", query)
	}
	if len(args) != 16 {
		t.Fatalf("args len = %d, want 16", len(args))
	}
	if args[6] != "{}" {
		t.Errorf("empty attachments JSON = %v, want {}", args[6])
	}
	if args[14] != `{"currencies":[{"currency":"chip","amount":10}]}` {
		t.Errorf("non-empty attachments JSON = %v", args[14])
	}
}

func TestBizTypeForSource(t *testing.T) {
	saved := sources
	t.Cleanup(func() { sources = saved })

	RegisterSource("test_custom", "测试来源", "custom_biz")
	RegisterSource("test_default", "默认来源")

	if got := bizTypeForSource("test_custom"); got != "custom_biz" {
		t.Errorf("custom source: got %q, want %q", got, "custom_biz")
	}
	if got := bizTypeForSource("test_default"); got != BizClaim {
		t.Errorf("default source: got %q, want %q", got, BizClaim)
	}
	if got := bizTypeForSource("unknown"); got != BizClaim {
		t.Errorf("unknown source: got %q, want %q", got, BizClaim)
	}
}
