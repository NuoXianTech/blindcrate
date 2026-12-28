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

	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

type venueInfo struct {
	Code     string   `json:"code"`
	Name     string   `json:"name"`
	Modes    []string `json:"modes"`
	Eligible bool     `json:"eligible"`
	Currency string   `json:"currency"`
}

type venueList struct {
	Venues []venueInfo `json:"venues"`
}

type venueInput struct {
	Venue string `json:"venue" jsonschema:"地图代码"`
}

type admission struct {
	Eligible  bool             `json:"eligible"`
	Practice  bool             `json:"practice"`
	GamesLeft int64            `json:"games_left"`
	Missing   []venue.CostLine `json:"missing_costs,omitempty"`
	Reasons   []string         `json:"reasons,omitempty"`
}

type venueDetail struct {
	Admission  map[string]admission `json:"admission"`
	Budget     map[string]int64     `json:"budget_left,omitempty"`
	ProfitLeft map[string]int64     `json:"profit_left,omitempty"`

	Carry             int64             `json:"carry"`
	Required          int64             `json:"required_bid_currency"`
	Funded            bool              `json:"has_bid_funds"`
	RankedSeconds     int32             `json:"ranked_round_seconds"`
	Venue             venueInfo         `json:"venue"`
	Rules             venue.AuctionRule `json:"rules"`
	AgentRoundSeconds int32             `json:"agent_round_seconds"`
	Entry             []venue.CostLine  `json:"entry_cost,omitempty"`
	PVE               venue.PveView     `json:"pve"`
	Lots              venue.LotsView    `json:"lots"`
	Odds              []venue.GridOdds  `json:"odds"`
	NonRankedPractice bool              `json:"non_ranked_practice"`
	RankedValue       venue.ValueRange  `json:"ranked_value"`
}

func info(c caller, v venue.VenueView) venueInfo {
	out := venueInfo{Code: v.Code, Name: v.Name, Eligible: v.Eligible, Currency: v.BidCurrency}
	if !c.token.AllowsVenue(c.cfg, v.Code) {
		return out
	}
	for _, kind := range []string{venue.ModePve, venue.ModeRanked} {
		enabled := v.PveEnabled
		if kind == venue.ModeRanked {
			enabled = v.RankedEnabled
		}
		if enabled && c.token.Allows(c.cfg, kind) {
			out.Modes = append(out.Modes, kind)
		}
	}
	return out
}

func listVenues(ctx context.Context, c caller, _ struct{}) (venueList, error) {
	views, err := venue.QueryVenues(ctx, c.token.UserID)
	result := venueList{Venues: []venueInfo{}}
	if err != nil {
		return result, err
	}
	for _, v := range views {
		if row := info(c, v); len(row.Modes) > 0 {
			result.Venues = append(result.Venues, row)
		}
	}

	return result, err
}

func getVenue(ctx context.Context, c caller, in venueInput) (venueDetail, error) {
	var result venueDetail
	if len(in.Venue) > 32 || !c.token.AllowsVenue(c.cfg, in.Venue) {
		return result, fault.NotFound(venue.VenueNotFound)
	}
	v, err := venue.QueryVenue(ctx, c.token.UserID, in.Venue)
	if err != nil {
		return result, err
	}
	result.Venue = info(c, v.VenueView)
	if len(result.Venue.Modes) == 0 {
		return result, fault.NotFound(venue.VenueNotFound)
	}
	result.Rules = v.Auction
	result.AgentRoundSeconds = max(v.Auction.RoundSeconds, c.cfg.RoundSeconds)
	result.RankedSeconds = v.Auction.RoundSeconds
	tx := db.DB(ctx)
	result.Carry, err = auction.CarryOf(tx, c.token.UserID, &venue.Venue{Code: v.Code, Auction: v.Auction})
	if err != nil {
		return result, err
	}
	result.Required = result.Carry + v.Auction.EntryFee

	result.Entry = v.EntryCost
	result.PVE = v.Pve
	result.NonRankedPractice = venue.PracticeOnly(v.Pve.PracticeOnly, v.Pve.ProfitCaps)
	result.Lots, result.Odds = v.Lots, v.LotSlots
	result.RankedValue = v.ValueRange
	err = result.preview(ctx, c)
	return result, err
}

// preview 仅供选图，真正准入时在账号锁内重新核对。
func (v *venueDetail) preview(ctx context.Context, c caller) error {
	tx := db.DB(ctx)
	uid := c.token.UserID
	left, err := match.AgentGamesLeft(tx, c.token, c.cfg)
	if err != nil {
		return err
	}
	st, err := match.QueryMatchmakingStatus(ctx, uid)
	if err != nil {
		return err
	}
	v.Budget, err = auction.AgentBudget(tx, c.token)
	if err != nil {
		return err
	}
	v.ProfitLeft = map[string]int64{}
	for _, cap := range v.PVE.ProfitCaps {
		v.ProfitLeft[cap.Scope] = max(0, cap.Limit-cap.Profit)
	}
	var cost reward.Bundle
	ids := []uint64{}
	for _, line := range v.Entry {
		if line.Currency != "" {
			cost.Currencies = append(cost.Currencies, reward.CurrencyLine{Currency: line.Currency, Amount: line.Amount})
		} else {
			ids = append(ids, line.ItemID)
		}
	}
	var balances []wallet.Balance
	if err := tx.Where("user_id=?", uid).Find(&balances).Error; err != nil {
		return err
	}
	funds := map[string]int64{}
	for _, b := range balances {
		funds[b.Currency] = b.Balance
	}
	v.Funded = funds[v.Venue.Currency] >= v.Required
	items := map[uint64]int64{}
	if len(ids) > 0 {
		var rows []inventory.UserItem
		if err := tx.Where("user_id=? AND item_id IN ?", uid, ids).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			items[row.ItemID] = row.Quantity
		}
	}
	missing := missingCosts(v.Entry, v.Venue.Currency, v.Carry, funds, items)
	v.Admission = map[string]admission{}
	for _, mode := range []string{venue.ModePve, venue.ModeRanked} {
		a := admission{GamesLeft: left, Practice: mode == venue.ModePve && v.NonRankedPractice}
		if !slices.Contains(v.Venue.Modes, mode) {
			a.Reasons = append(a.Reasons, "未开放或未授权该模式")
		} else if mode == venue.ModeRanked {
			reason, err := ranked.AfkBanReason(ctx, uid)
			if err != nil {
				return err
			}
			if reason != "" {
				a.Reasons = append(a.Reasons, reason)
			}
		}
		if !v.Venue.Eligible {
			a.Reasons = append(a.Reasons, "未满足地图入场条件")
		}
		if left == 0 {
			a.Reasons = append(a.Reasons, "今日智能体对局已达上限")
		}
		if st.MatchID != nil || st.Queue != nil {
			a.Reasons = append(a.Reasons, "账号正在排队或对局")
		}
		if !a.Practice {
			a.Missing = missing
			if len(missing) > 0 {
				a.Reasons = append(a.Reasons, "带入资金或入场代价不足")
			}
			if reason := auction.BudgetReason(c.token.Limits, v.Budget, v.Venue.Currency, v.Carry, cost); reason != "" {
				a.Reasons = append(a.Reasons, reason)
			}
		}
		a.Eligible = len(a.Reasons) == 0
		v.Admission[mode] = a
	}
	return nil
}

func missingCosts(entry []venue.CostLine, currency string, carry int64, funds map[string]int64, items map[uint64]int64) []venue.CostLine {
	var missing []venue.CostLine
	costs := slices.Clone(entry)
	if i := slices.IndexFunc(costs, func(l venue.CostLine) bool { return l.Currency == currency }); i >= 0 {
		costs[i].Amount += carry
	} else {
		costs = append(costs, venue.CostLine{Currency: currency, Amount: carry})
	}
	for _, line := range costs {
		if line.Currency != "" {
			n := min(funds[line.Currency], line.Amount)
			funds[line.Currency] -= n
			line.Amount -= n
		} else {
			n := min(items[line.ItemID], line.Amount)
			items[line.ItemID] -= n
			line.Amount -= n
		}
		if line.Amount > 0 {
			missing = append(missing, line)
		}
	}
	return missing
}
