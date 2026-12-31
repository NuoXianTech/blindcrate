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

	"github.com/NuoXianTech/blindcrate/internal/apps/options"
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
	raw, err := json.Marshal(Token{Limits: Limits{Venues: options.DenyAll[options.Code]()}, TokenHash: h, Device: "private", UserID: 42})
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "hash") || strings.Contains(string(raw), "user_id") {
		t.Fatal(string(raw), err)
	}
}

func TestAgentDefaults(t *testing.T) {
	cfg := settings.Agent.Default()
	if cfg.Venues.Mode() != options.All || cfg.Enabled || !cfg.PVE || cfg.Ranked || cfg.DailyLimit != 20 || cfg.RoundSeconds != 60 {
		t.Fatal(cfg)
	}
}

func TestKeyRestrictions(t *testing.T) {
	allowed, err := options.NewScope(options.Include, []options.Code{"dock", "yard"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &settings.AgentSettings{Enabled: true, PVE: true, Ranked: true, Venues: allowed}
	player, err := options.NewScope(options.Include, []options.Code{"dock", "hill"})
	if err != nil {
		t.Fatal(err)
	}
	key := Token{Ranked: true, UseItems: true, Limits: Limits{DisablePVE: true, Venues: player, Items: []uint64{3}}}
	if key.Allows(cfg, "pve") || !key.Allows(cfg, "ranked") || key.AllowsVenue(cfg, "hill") || key.AllowsVenue(cfg, "yard") || !key.AllowsVenue(cfg, "dock") || key.AllowsItem(2) || !key.AllowsItem(3) {
		t.Fatal(key)
	}
	if (Limits{Venues: options.AllowAll[options.Code](), DailySpend: map[string]int64{"coin": -1}}).valid() {
		t.Fatal("negative budget")
	}
}

func TestVenueGrants(t *testing.T) {
	cfg := settings.Agent.Default()
	cfg.Enabled = true
	if (Limits{}).valid() || (Token{}).AllowsVenue(cfg, "dock") {
		t.Fatal("implicit map grant")
	}
	for _, raw := range []string{`{"venues":"dock,yard"}`, `{"venues":["dock"]}`, `{"venues":{"mode":"include","values":[]}}`} {
		var limits Limits
		if json.Unmarshal([]byte(raw), &limits) == nil {
			t.Fatal(raw)
		}
	}
	var token Token
	if err := json.Unmarshal([]byte(`{"limits":{"venues":{"mode":"exclude","values":["yard"]}}}`), &token); err != nil || !token.Limits.valid() {
		t.Fatal(err)
	}
	if !token.AllowsVenue(cfg, "dock") || token.AllowsVenue(cfg, "yard") {
		t.Fatal("token exclusion")
	}
	cfg.Venues, _ = options.NewScope(options.Exclude, []options.Code{"dock"})
	if token.AllowsVenue(cfg, "dock") || token.AllowsVenue(cfg, "yard") || !token.AllowsVenue(cfg, "new") {
		t.Fatal("admin exclusion")
	}
	if err := (Limits{Venues: cfg.Venues}).validateVenues(nil, cfg); err == nil {
		t.Fatal("out-of-scope selection accepted")
	}
	cfg.Venues = options.DenyAll[options.Code]()
	if token.VenueScope(cfg).Mode() != options.None || token.AllowsVenue(cfg, "new") {
		t.Fatal("revoked access")
	}
}

func TestEffectiveCapabilities(t *testing.T) {
	allow := options.AllowAll[options.Code]()
	cfg := &settings.AgentSettings{Enabled: true, PVE: true, Ranked: false, Venues: allow}
	selected, err := options.NewScope(options.Include, []options.Code{"dock"})
	if err != nil {
		t.Fatal(err)
	}
	token := Token{Ranked: true, UseItems: true, Limits: Limits{Venues: selected, History: true}}
	got := token.Capabilities(cfg)
	if !got.PVE || got.Ranked || !got.UseItems || !got.AccountHistory || got.VenueMode != options.Include {
		t.Fatal(got)
	}
	cfg.Venues, _ = options.NewScope(options.Exclude, []options.Code{"dock"})
	checkDenied := func() {
		t.Helper()
		got := token.Capabilities(cfg)
		if got.PVE || got.Ranked || got.UseItems || got.AccountHistory || got.VenueMode != options.None {
			t.Fatal(got)
		}
	}
	checkDenied()
	cfg.Venues, _ = options.NewScope(options.Exclude, []options.Code{"hidden_venue"})
	token.Limits.Venues = allow
	raw, err := json.Marshal(token.Capabilities(cfg))
	if err != nil || strings.Contains(string(raw), "hidden_venue") {
		t.Fatal(string(raw), err)
	}
	cfg.Venues = allow
	cfg.Enabled = false
	checkDenied()
}
