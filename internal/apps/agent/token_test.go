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

package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
)

func TestTokenScope(t *testing.T) {
	cfg := &settings.AgentSettings{Enabled: true, PVE: true}
	token := Token{Ranked: true}
	if !token.Allows(cfg, "pve") || token.Allows(cfg, "ranked") || token.Allows(cfg, "admin") {
		t.Fatal("mode policy")
	}
	cfg.Ranked = true
	if !token.Allows(cfg, "ranked") || (Token{}).Allows(cfg, "ranked") {
		t.Fatal("ranked needs both grants")
	}
	cfg.Enabled = false
	for _, mode := range []string{"pve", "ranked"} {
		if token.Allows(cfg, mode) {
			t.Fatal(mode)
		}
	}
}

func TestTokenSecrets(t *testing.T) {
	a, h := newSecret()
	b, _ := newSecret()
	if a == b || len(a) != 46 || len(h) != 32 {
		t.Fatal("bad key")
	}
	raw, err := json.Marshal(Token{TokenHash: h, Device: "private", UserID: 42})
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "hash") || strings.Contains(string(raw), "user_id") {
		t.Fatal(string(raw), err)
	}
}

func TestAgentDefaults(t *testing.T) {
	cfg := settings.Agent.Default()
	if cfg.Enabled || !cfg.PVE || cfg.Ranked || cfg.DailyLimit != 20 || cfg.RoundSeconds != 60 {
		t.Fatal(cfg)
	}
}

func TestKeyRestrictions(t *testing.T) {
	cfg := &settings.AgentSettings{Enabled: true, PVE: true, Ranked: true, Venues: "dock,yard"}
	key := Token{Ranked: true, UseItems: true, Limits: Limits{DisablePVE: true, Venues: []string{"dock", "hill"}, Items: []uint64{3}}}
	if key.Allows(cfg, "pve") || !key.Allows(cfg, "ranked") || key.AllowsVenue(cfg, "hill") || key.AllowsVenue(cfg, "yard") || !key.AllowsVenue(cfg, "dock") || key.AllowsItem(2) || !key.AllowsItem(3) {
		t.Fatal(key)
	}
	if (Limits{DailySpend: map[string]int64{"coin": -1}}).valid() {
		t.Fatal("negative budget")
	}
}
