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
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
)

// Capabilities 只描述授权，不代表满足入场条件、还有预算或当前可以操作。
type Capabilities struct {
	ClaimMissions    bool         `json:"claim_missions"`
	Checkin          bool         `json:"checkin"`
	ClaimMail        bool         `json:"claim_mail"`
	BuyShop          bool         `json:"buy_shop"`
	SellCollectibles bool         `json:"sell_collectibles"`
	PVE              bool         `json:"pve"`
	Ranked           bool         `json:"ranked"`
	UseItems         bool         `json:"use_items"`
	AccountHistory   bool         `json:"account_history"`
	VenueMode        options.Mode `json:"venue_mode" jsonschema:"仅提供授权范围模式，实际可选地图请查询 list_venues"`
}

func (t Token) Capabilities(cfg *settings.AgentSettings) Capabilities {
	scope := t.VenueScope(cfg)
	hasVenue := scope.Mode() != options.None
	pve, ranked := hasVenue && t.Allows(cfg, "pve"), hasVenue && t.Allows(cfg, "ranked")
	// 不返回交集中的编码，避免向调用方披露管理员排除的地图。
	playable := pve || ranked
	active := cfg.Enabled && !t.Paused
	return Capabilities{
		Checkin:          active && cfg.Checkin && t.Limits.Checkin,
		ClaimMail:        active && cfg.ClaimMail && t.Limits.ClaimMail,
		ClaimMissions:    active && cfg.ClaimMissions && t.Limits.ClaimMissions,
		BuyShop:          active && cfg.BuyShop && t.Limits.BuyShop,
		SellCollectibles: active && cfg.SellCollectibles && t.Limits.SellCollectibles,
		PVE:              pve,
		Ranked:           ranked,
		UseItems:         t.UseItems && playable,
		AccountHistory:   t.Limits.History && playable,
		VenueMode:        scope.Mode(),
	}
}
