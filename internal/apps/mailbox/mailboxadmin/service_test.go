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

package mailboxadmin

import (
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestSameSendRequest(t *testing.T) {
	chip := reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "chip", Amount: 100}}}
	existing := []mailbox.Mail{
		{UserID: 1, Sender: "系统", Title: "补偿", Content: "说明", Attachments: chip},
		{UserID: 2, Sender: "系统", Title: "补偿", Content: "说明", Attachments: chip},
	}
	sameLetter := &mailbox.Letter{Sender: "系统", Title: "补偿", Content: "说明", Attachments: chip}

	if !sameSendRequest(existing, []uint64{1, 2}, sameLetter) {
		t.Fatal("identical request should match")
	}

	cases := []struct {
		name    string
		userIDs []uint64
		letter  mailbox.Letter
	}{
		{"extra user", []uint64{1, 2, 3}, *sameLetter},
		{"different user", []uint64{1, 3}, *sameLetter},
		{"different title", []uint64{1, 2}, mailbox.Letter{Sender: "系统", Title: "改标题", Content: "说明", Attachments: chip}},
		{"different content", []uint64{1, 2}, mailbox.Letter{Sender: "系统", Title: "补偿", Content: "改内容", Attachments: chip}},
		{"different sender", []uint64{1, 2}, mailbox.Letter{Sender: "客服", Title: "补偿", Content: "说明", Attachments: chip}},
		{"different attachments", []uint64{1, 2}, mailbox.Letter{Sender: "系统", Title: "补偿", Content: "说明"}},
	}
	for _, c := range cases {
		if sameSendRequest(existing, c.userIDs, &c.letter) {
			t.Errorf("%s: expected mismatch", c.name)
		}
	}
}

func TestMailIndex(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=localhost"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := tx.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	uid := uint64(42)
	for _, tc := range []struct {
		name                 string
		req                  ListMailsRequest
		userRows, broadcasts bool
	}{
		{"all", ListMailsRequest{}, true, true},
		{"personal", ListMailsRequest{Source: mailbox.SourceAdmin}, true, false},
		{"broadcast", ListMailsRequest{Source: mailbox.SourceBroadcast}, false, true},
		{"inbox", ListMailsRequest{UserID: &uid}, true, false},
		{"delivery", ListMailsRequest{UserID: &uid, Source: mailbox.SourceBroadcast}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.Keyword = "维护"
			sql := tx.ToSQL(func(q *gorm.DB) *gorm.DB {
				return q.Table("(?) AS entries", mailIndex(q, &tc.req)).Order("created_at DESC, id DESC, is_broadcast DESC").Limit(20).Find(&[]mailKey{})
			})
			if strings.Contains(sql, `FROM "mails"`) != tc.userRows ||
				strings.Contains(sql, `FROM "mail_broadcasts"`) != tc.broadcasts ||
				strings.Contains(sql, "UNION ALL") != (tc.userRows && tc.broadcasts) ||
				strings.Contains(sql, "source <> 'broadcast'") != (tc.userRows && tc.broadcasts) ||
				strings.Contains(sql, "user_id = 42") != (tc.req.UserID != nil) ||
				strings.Contains(sql, "deleted_at") {
				t.Fatalf("unexpected mail selection: %s", sql)
			}
			var total int64
			count := tx.Table("(?) AS entries", mailIndex(tx, &tc.req)).Count(&total)
			if count.Error != nil || !strings.Contains(count.Statement.SQL.String(), "count(*)") {
				t.Fatalf("count query failed: %v %s", count.Error, count.Statement.SQL.String())
			}
			if !strings.Contains(sql, "ILIKE '%维护%'") || strings.Count(sql, "LIMIT 20") != 1 {
				t.Fatal("missing keyword or global pagination")
			}
		})
	}
}

func TestBroadcastMailItem(t *testing.T) {
	b := broadcastItem{Broadcast: mailbox.Broadcast{ID: 42, Title: "维护补偿"}, Expanded: 9, Claimed: 3}
	row := b.mailItem()
	if row.Broadcast == nil || row.Broadcast.Expanded != 9 || row.Broadcast.Claimed != 3 || row.Source != mailbox.SourceBroadcast || row.SourceID != "42" || row.Title != b.Title {
		t.Fatal(row)
	}
}
