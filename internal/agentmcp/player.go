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

package agentmcp

import (
	"context"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

// MCP 从导出字段生成响应结构，显式描述密钥的地图范围。
type playerLimits struct {
	agent.Limits
	Venues options.ScopeData[options.Code] `json:"venues"`
}

type playerInfo struct {
	KeepOneCollectible  bool                 `json:"keep_one_collectible" jsonschema:"玩家的收藏保护开关，仅玩家可修改。开启时每种藏品至少保留一件"`
	GameSettingsVersion int64                `json:"game_settings_version"`
	Limits              playerLimits         `json:"limits"`
	Version             string               `json:"server_version"`
	UseItems            bool                 `json:"use_items"`
	Balances            []wallet.BalanceItem `json:"balances"`
	Rating              int32                `json:"rating"`
	Tier                string               `json:"tier,omitempty"`
	Today               int64                `json:"today"`
	Remaining           int64                `json:"games_left"`
	Busy                bool                 `json:"busy"`
}

// 只展示生效的权限。地图保留密钥自己的范围，不公开管理员排除的地图编码。
func playerAccess(limits agent.Limits, grants agent.Capabilities) playerInfo {
	limits.Checkin, limits.ClaimMail = grants.Checkin, grants.ClaimMail
	limits.ClaimMissions, limits.BuyShop, limits.SellCollectibles = grants.ClaimMissions, grants.BuyShop, grants.SellCollectibles
	limits.History, limits.DisablePVE = grants.AccountHistory, !grants.PVE
	if !grants.UseItems {
		limits.Items = nil
	}
	if !grants.PVE && !grants.Ranked {
		limits.Venues = options.DenyAll[options.Code]()
		limits.DailyGames, limits.MaxCarry = 0, 0
	}
	return playerInfo{Version: Version, Limits: playerLimits{Limits: limits, Venues: limits.Venues.Data()}, UseItems: grants.UseItems}
}

func getPlayer(ctx context.Context, c caller, _ struct{}) (playerInfo, error) {
	uid := c.token.UserID
	tx := db.DB(ctx)
	grants := c.token.Capabilities(c.cfg)
	p := playerAccess(c.token.Limits, grants)
	prefs, err := playersettings.Read(tx, uid)
	if err != nil {
		return p, err
	}
	p.KeepOneCollectible, p.GameSettingsVersion = prefs.KeepOneCollectible, prefs.Version
	balances, err := wallet.QueryBalances(ctx, uid, false)
	if err != nil {
		return p, err
	}
	p.Balances = balances
	rating, err := ranked.Query(tx, uid, time.Now())
	if err != nil {
		return p, err
	}
	p.Rating = rating.Rating
	if rating.Tier != nil {
		p.Tier = rating.Tier.Name
	}
	p.Today, err = match.AgentGamesToday(tx, uid)
	if err != nil {
		return p, err
	}
	if grants.PVE || grants.Ranked {
		p.Remaining, err = match.GamesLeft(tx, c.token, c.cfg, p.Today)
		if err != nil {
			return p, err
		}
	}
	st, err := match.QueryMatchmakingStatus(ctx, uid)
	if err != nil {
		return p, err
	}
	p.Busy = st.Queue != nil || st.MatchID != nil
	return p, nil
}

func currentMatch(ctx context.Context, c caller, _ struct{}) (game, error) {
	id, err := match.CurrentAgentRequest(ctx, c.token)
	if err != nil {
		return game{}, err
	}
	if id == "" {
		return game{Status: "idle"}, nil
	}
	return getMatch(ctx, c, ticket{RequestID: id})
}

type itemList struct {
	Items []auction.UsableItem `json:"items"`
}

func listItems(ctx context.Context, c caller, in ticket) (itemList, error) {
	if !c.token.UseItems {
		return itemList{}, fault.Forbidden("密钥未授权使用道具")
	}
	m, err := c.current(ctx, in)
	if err != nil {
		return itemList{}, err
	}
	if m == nil {
		return itemList{}, fault.NotFound(match.MatchNotFound)
	}
	items, err := auction.QueryUsableItems(ctx, c.token.UserID, m.PublicID)
	items = slices.DeleteFunc(items, func(i auction.UsableItem) bool { return !c.token.AllowsItem(i.ItemID) })
	return itemList{Items: items}, err
}

type itemInput struct {
	ticket
	Round  int32  `json:"round"`
	ItemID uint64 `json:"item_id"`
}

func useItem(ctx context.Context, c caller, in itemInput) (game, error) {
	if !c.token.AllowsItem(in.ItemID) {
		return game{}, fault.Forbidden("密钥未授权使用道具")
	}
	m, err := c.current(ctx, in.ticket)
	if err != nil {
		return game{}, err
	}
	if m == nil {
		return game{}, fault.NotFound(match.MatchNotFound)
	}
	v, err := auction.UseItem(ctx, c.token.UserID, &auction.UseRequest{AgentTokenID: c.token.ID, MatchID: m.PublicID, Round: in.Round, ItemID: in.ItemID})
	if err != nil {
		return game{}, err
	}
	return observe(in.ticket, v, time.Now(), c.token.UseItems), nil
}
