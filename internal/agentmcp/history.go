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
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

type historyFilter struct {
	Venue    string `json:"venue,omitempty"`
	Mode     string `json:"mode,omitempty" jsonschema:"pve 或 ranked"`
	Source   string `json:"source,omitempty" jsonschema:"默认 key；已授权账号战绩时可选 manual、agent、all"`
	Practice *bool  `json:"practice,omitempty"`
}
type historyInput struct {
	historyFilter
	Page int `json:"page,omitempty" jsonschema:"从 1 开始"`
	Size int `json:"size,omitempty" jsonschema:"默认 10，最多 50"`
}
type record struct {
	ItemUses  int64           `json:"-"`
	MatchID   string          `json:"match_id"`
	Mode      string          `json:"mode"`
	Agent     bool            `json:"agent"`
	CreatedAt time.Time       `json:"created_at"`
	Summary   auction.Summary `json:"summary"`
}
type historyPage struct {
	Matches []record `json:"matches"`
	HasMore bool     `json:"has_more"`
}

func (c caller) historyQuery(ctx context.Context, f historyFilter) (*gorm.DB, error) {
	if len(f.Venue) > 32 || f.Mode != "" && f.Mode != "pve" && f.Mode != "ranked" {
		return nil, fault.Invalid(fault.InvalidParams)
	}
	if f.Source != "" && f.Source != "key" && !c.token.Limits.History {
		return nil, fault.Forbidden("密钥未授权查看账号战绩")
	}
	q := db.DB(ctx).Table("matches").
		Joins("JOIN match_players mp ON mp.match_id=matches.id").
		Where("mp.user_id=? AND matches.status IN ?", c.token.UserID, []string{match.StatusFinished, match.StatusCancelled})
	switch f.Source {
	case "", "key":
		q = q.Where("mp.agent_token_id=?", c.token.ID)
	case "manual":
		q = q.Where("mp.agent_token_id=0")
	case "agent":
		q = q.Where("mp.agent_token_id<>0")
	case "all":
	default:
		return nil, fault.Invalid(fault.InvalidParams)
	}
	if f.Practice != nil {
		q = q.Joins("JOIN auction_players ap ON ap.match_id=mp.match_id AND ap.seat=mp.seat").Where("ap.is_practice=?", *f.Practice)
	}
	modes := []string{}
	for _, mode := range []string{"pve", "ranked"} {
		if c.token.Allows(c.cfg, mode) {
			modes = append(modes, mode)
		}
	}
	q = q.Where("split_part(matches.mode, ':', 1) IN ?", modes)
	q = filterVenues(q, c.token.VenueScope(c.cfg))
	return match.FilterMode(q, f.Mode, f.Venue), nil
}

func filterVenues(q *gorm.DB, scope options.Scope[options.Code]) *gorm.DB {
	switch scope.Mode() {
	case options.All:
		return q
	case options.Include:
		return q.Where("split_part(matches.mode, ':', 2) IN ?", scope.Values())
	case options.Exclude:
		return q.Where("split_part(matches.mode, ':', 2) NOT IN ?", scope.Values())
	default:
		return q.Where("FALSE")
	}
}

type historyRow struct {
	ID        uint64
	PublicID  match.PublicID
	Mode      string
	CreatedAt time.Time
	IsAgent   bool
	Uses      int64
}

func history(ctx context.Context, c caller, f historyFilter, offset, size int, counts bool) (historyPage, error) {
	out := historyPage{Matches: []record{}}
	q, err := c.historyQuery(ctx, f)
	if err != nil {
		return out, err
	}
	fields := "matches.id, matches.public_id, matches.mode, matches.created_at, mp.agent_token_id<>0 AS is_agent"
	if counts {
		q = q.Where("matches.status=?", match.StatusFinished)
		fields += ", (SELECT count(*) FROM auction_uses u WHERE u.match_id=mp.match_id AND u.seat=mp.seat) AS uses"
	}
	var rows []historyRow
	if err = q.Select(fields).Order("matches.id DESC").Offset(offset).Limit(size + 1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return out, err
	}
	if len(rows) > size {
		out.HasMore = true
		rows = rows[:size]
	}
	ids := make([]uint64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	summaries, err := auction.QuerySummaries(ctx, c.token.UserID, ids)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		mode, _, _ := strings.Cut(r.Mode, ":")
		out.Matches = append(out.Matches, record{ItemUses: r.Uses, MatchID: r.PublicID.String(), Mode: mode, Agent: r.IsAgent, CreatedAt: r.CreatedAt, Summary: summaries[r.ID]})
	}
	return out, nil
}

func listMatches(ctx context.Context, c caller, in historyInput) (historyPage, error) {
	if in.Page < 0 || in.Page > 10000 || in.Size < 0 || in.Size > 50 {
		return historyPage{}, fault.Invalid(fault.InvalidParams)
	}
	if in.Size == 0 {
		in.Size = 10
	}
	out, err := history(ctx, c, in.historyFilter, (max(1, in.Page)-1)*in.Size, in.Size, false)
	return out, err
}

type reviewInput struct {
	MatchID string `json:"match_id" jsonschema:"list_matches 返回的对局编号"`
}
type review struct {
	MatchID string                 `json:"match_id"`
	Mode    string                 `json:"mode"`
	Venue   auction.VenueInfo      `json:"venue"`
	Self    auction.SelfView       `json:"self"`
	Result  *auction.WarehouseView `json:"result"`
	Lots    []auction.LotView      `json:"lots"`
	Net     int64                  `json:"net_profit"`
}

func getReview(ctx context.Context, c caller, in reviewInput) (review, error) {
	var id match.PublicID
	if id.UnmarshalText([]byte(in.MatchID)) != nil {
		return review{}, fault.Invalid("无效的 match_id")
	}
	f := historyFilter{}
	if c.token.Limits.History {
		f.Source = "all"
	}
	q, err := c.historyQuery(ctx, f)
	if err != nil {
		return review{}, err
	}
	var count int64
	if err = q.Where("matches.public_id=?", id).Count(&count).Error; err != nil {
		return review{}, err
	}
	if count == 0 {
		return review{}, fault.NotFound(match.MatchNotFound)
	}
	v, err := auction.QueryAuction(ctx, c.token.UserID, id)
	if err != nil {
		return review{}, err
	}
	if v.Warehouse == nil {
		return review{}, fault.Conflict("对局尚未结算")
	}
	for i := range v.Lots {
		lot := &v.Lots[i]
		lot.Pieces = nil
		lot.ScanFrom = nil
		lot.Footprints = nil
	}
	return review{in.MatchID, v.Mode, v.Venue, v.Self, v.Warehouse, v.Lots, v.Self.Profit - v.Self.EntryFee}, nil
}

type statsInput struct {
	historyFilter
	Limit int `json:"limit,omitempty" jsonschema:"最近多少局，默认 20，最多 100"`
}
type group struct {
	Venue    string `json:"venue"`
	Mode     string `json:"mode"`
	Currency string `json:"currency"`
	Practice bool   `json:"practice"`
}
type totals struct {
	group
	Games       int     `json:"games"`
	Wins        int     `json:"wins"`
	WonLots     int32   `json:"won_lots"`
	Lots        int32   `json:"lots"`
	Uses        int64   `json:"item_uses"`
	Net         int64   `json:"net_profit"`
	Average     float64 `json:"average_profit"`
	WinRate     float64 `json:"win_rate"`
	LotRate     float64 `json:"lot_win_rate"`
	RatingDelta int64   `json:"rating_delta"`
}
type statistics struct {
	Groups       []totals     `json:"groups"`
	HasMore      bool         `json:"has_more"`
	AccountTotal stats.Values `json:"account_total,omitempty" jsonschema:"仅完整账号范围时提供的游戏累计指标，独立于最近对局样本"`
}

func getStatistics(ctx context.Context, c caller, in statsInput) (statistics, error) {
	if in.Limit < 0 || in.Limit > 100 {
		return statistics{}, fault.Invalid(fault.InvalidParams)
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	page, err := history(ctx, c, in.historyFilter, 0, in.Limit, true)
	if err != nil {
		return statistics{}, err
	}
	out := statistics{Groups: aggregate(page.Matches), HasMore: page.HasMore}
	if in.Source == "all" && in.Practice == nil && in.Venue == "" && in.Mode == "" && c.token.VenueScope(c.cfg).Mode() == options.All && c.token.Allows(c.cfg, "ranked") && c.token.Allows(c.cfg, "pve") {
		data, err := stats.QueryUserStats(db.DB(ctx), c.token.UserID, stats.ScopeAll, time.Now())
		if err != nil {
			return statistics{}, err
		}
		out.AccountTotal = data.Total
	}
	return out, nil
}
func aggregate(records []record) []totals {
	result := []totals{}
	indexes := map[group]int{}
	for _, r := range records {
		s := r.Summary
		key := group{s.Venue, r.Mode, s.BidCurrency, s.IsPractice}
		j, ok := indexes[key]
		if !ok {
			j = len(result)
			indexes[key] = j
			result = append(result, totals{group: key})
		}
		g := &result[j]
		g.Games++
		g.Uses += r.ItemUses
		if s.Rank == 1 {
			g.Wins++
		}
		g.Lots += s.LotCount
		g.WonLots += s.WonLots
		g.Net += s.Profit - s.EntryFee
		g.RatingDelta += int64(s.RatingDelta)
		g.Average = float64(g.Net) / float64(g.Games)
		g.WinRate = float64(g.Wins) / float64(g.Games)
		if g.Lots > 0 {
			g.LotRate = float64(g.WonLots) / float64(g.Lots)
		}
	}
	return result
}
