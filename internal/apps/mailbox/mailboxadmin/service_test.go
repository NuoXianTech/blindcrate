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
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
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
