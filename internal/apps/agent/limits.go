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
	"slices"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
)

// 地图授权必须显式指定。设置每日预算后只允许消耗明确列出的货币。
type Limits struct {
	ClaimMissions    bool                        `json:"claim_missions"`
	Checkin          bool                        `json:"checkin"`
	ClaimMail        bool                        `json:"claim_mail"`
	BuyShop          bool                        `json:"buy_shop"`
	SellCollectibles bool                        `json:"sell_collectibles"`
	DisablePVE       bool                        `json:"disable_pve"`
	DailyGames       int64                       `json:"daily_games"`
	MaxCarry         int64                       `json:"max_carry"`
	DailySpend       map[string]int64            `json:"daily_spend,omitempty"`
	Venues           options.Scope[options.Code] `json:"venues" binding:"required"`
	Items            []uint64                    `json:"items,omitempty"`
	History          bool                        `json:"history"`
}

func (l Limits) valid() bool {
	venues := l.Venues.Values()
	if l.DailyGames < 0 || l.DailyGames > 10000 || l.MaxCarry < 0 || len(l.DailySpend) > 64 ||
		l.Venues.Mode() == "" || len(venues) > options.MaxScopeValues || len(l.Items) > 256 || slices.Contains(l.Items, 0) {
		return false
	}
	for _, key := range venues {
		v := string(key)
		if len(v) > 32 || strings.Contains(v, ":") {
			return false
		}
	}
	for k, v := range l.DailySpend {
		if k == "" || len(k) > 32 || strings.TrimSpace(k) != k || v < 0 {
			return false
		}
	}
	return true
}

func (t Token) allowsPlay(cfg *settings.AgentSettings) bool {
	return t.Allows(cfg, "pve") || t.Allows(cfg, "ranked")
}

func (t Token) AllowsVenue(cfg *settings.AgentSettings, code string) bool {
	return t.allowsPlay(cfg) && AllowsVenue(cfg, code) && t.Limits.Venues.Allows(options.Code(code))
}

// VenueScope 用于批量查询，单次鉴权直接检查两层，避免重复构造交集。
func (t Token) VenueScope(cfg *settings.AgentSettings) options.Scope[options.Code] {
	if !t.allowsPlay(cfg) {
		return options.DenyAll[options.Code]()
	}
	return cfg.Venues.Intersect(t.Limits.Venues)
}

func (t Token) AllowsItem(id uint64) bool {
	return !t.Paused && t.UseItems && (len(t.Limits.Items) == 0 || slices.Contains(t.Limits.Items, id))
}
