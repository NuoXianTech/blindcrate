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

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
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

type venueDetail struct {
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
	if !agent.AllowsVenue(c.cfg, v.Code) {
		return out
	}
	for _, kind := range []string{venue.ModePve, venue.ModeAI, venue.ModeRanked} {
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
	return result, nil
}

func getVenue(ctx context.Context, c caller, in venueInput) (venueDetail, error) {
	var result venueDetail
	if len(in.Venue) > 32 || !agent.AllowsVenue(c.cfg, in.Venue) {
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
	result.Entry = v.EntryCost
	result.PVE = v.Pve
	result.NonRankedPractice = venue.PracticeOnly(v.Pve.PracticeOnly, v.Pve.ProfitCaps)
	result.Lots, result.Odds = v.Lots, v.LotSlots
	result.RankedValue = v.ValueRange
	return result, nil
}
