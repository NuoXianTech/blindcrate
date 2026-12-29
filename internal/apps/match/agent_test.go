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

package match

import (
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
)

func TestQueuePolicy(t *testing.T) {
	allowed, err := options.NewScope(options.Include, []options.Code{"dock", "yard"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &settings.AgentSettings{Enabled: true, PVE: true, Ranked: true, Venues: allowed}
	if !allowedQueue(cfg, "ranked:dock") || !allowedQueue(cfg, "pve:yard") || allowedQueue(cfg, "pve:other") {
		t.Fatal("venue filter")
	}
	cfg.Ranked = false
	if allowedQueue(cfg, "ranked:dock") || !allowedQueue(cfg, "pve:dock") {
		t.Fatal("ranked disabled")
	}
	cfg.Enabled = false
	if allowedQueue(cfg, "pve:dock") {
		t.Fatal("access disabled")
	}
}

func TestAgentOrigin(t *testing.T) {
	const raw = `{"match_id":"0","agent":{"mode":"ranked:dock","token_id":"9007199254740993","request_id":"example"}}`
	users, err := decodeQueuedUsers([]string{"123", "1700000000000", "0", raw})
	if err != nil || len(users) != 1 || users[0].Agent == nil || users[0].Agent.TokenID != 9007199254740993 || users[0].Origin != raw {
		t.Fatalf("%+v %v", users, err)
	}
	users[0].JoinedAt = time.Now().Add(-agentQueueLifetime).UnixMilli()
	if checkAgentEntry(nil, "ranked:dock", users[0]) == nil {
		t.Fatal("stale ticket")
	}
}
