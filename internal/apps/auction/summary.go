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

package auction

import (
	"context"

	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

// Summary 对局记录中暗拍的摘要, 金额为出价货币的最小单位
type Summary struct {
	Venue       string        `json:"venue"`      // 地图代码
	VenueName   string        `json:"venue_name"` // 开局时的地图名称
	BidCurrency string        `json:"bid_currency"`
	Outcome     string        `json:"outcome"`      // 仓库结算前为空, 之后为 sold(至少成交一个拍品)、unsold 或 cancelled
	LotCount    int32         `json:"lot_count"`    // 拍品数
	WonLots     int32         `json:"won_lots"`     // 自己拿下的拍品数
	Spent       int64         `json:"spent"`        // 自己拿下的拍品的成交价之和
	Profit      int64         `json:"profit"`       // 自己拿下的拍品的盈亏, 不含入场费和入场代价, 结算前为 0
	EntryFee    int64         `json:"entry_fee"`    // 自己实际扣除的出价货币的入场费, 练习局和已退还时为 0
	EntryCost   []reward.Line `json:"entry_cost"`   // 自己实际扣除的其余入场代价, 同上为空
	Rank        int16         `json:"rank"`         // 自己的名次, 全部流拍时为 0
	IsPractice  bool          `json:"is_practice"`  // 自己打的是否为练习局
	RatingDelta int32         `json:"rating_delta"` // 自己段位分的变化, 只有排位且至少成交一个拍品时有
}

// Summaries 实现 match.Summarizer, 为对局记录附带地图、拍品数、自己拿下的拍品数和盈亏
func (p *provider) Summaries(ctx context.Context, viewerID uint64, matchIDs []uint64) (map[uint64]any, error) {
	rows, err := QuerySummaries(ctx, viewerID, matchIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]any, len(rows))
	for id, row := range rows {
		out[id] = row
	}
	return out, nil
}

func QuerySummaries(ctx context.Context, viewerID uint64, matchIDs []uint64) (map[uint64]Summary, error) {
	tx := db.DB(ctx)
	var matches []Match
	if err := tx.Select("match_id, venue, outcome, lot_count").Where("match_id IN ?", matchIDs).Find(&matches).Error; err != nil {
		return nil, err
	}
	var players []Player
	if err := playersWithRank(tx).Where("auction_players.match_id IN ? AND auction_players.user_id = ?", matchIDs, viewerID).Find(&players).Error; err != nil {
		return nil, err
	}
	mine := make(map[uint64]*Player, len(players))
	for i := range players {
		mine[players[i].MatchID] = &players[i]
	}
	var won []struct {
		MatchID uint64
		Lots    int32
	}
	if err := tx.Model(&Lot{}).Select("auction_lots.match_id, COUNT(*) AS lots").
		Joins("JOIN auction_players ap ON ap.match_id = auction_lots.match_id AND ap.seat = auction_lots.winner_seat").
		Where("auction_lots.match_id IN ? AND auction_lots.outcome = ? AND ap.user_id = ?", matchIDs, OutcomeSold, viewerID).
		Group("auction_lots.match_id").Scan(&won).Error; err != nil {
		return nil, err
	}
	wonLots := make(map[uint64]int32, len(won))
	for _, w := range won {
		wonLots[w.MatchID] = w.Lots
	}
	rests := make([]reward.Bundle, len(matches))
	fees := make([]int64, len(matches))
	for i, m := range matches {
		if player := mine[m.MatchID]; player != nil {
			fees[i], rests[i] = splitEntry(player.EntryCost, m.Venue.BidCurrency)
		}
	}
	lines, err := entryLines(tx, rests)
	if err != nil {
		return nil, err
	}
	summaries := make(map[uint64]Summary, len(matches))
	for i, m := range matches {
		summary := Summary{
			Venue:       m.Venue.Code,
			VenueName:   m.Venue.Name,
			BidCurrency: m.Venue.BidCurrency,
			Outcome:     m.Outcome,
			LotCount:    m.LotCount,
			EntryFee:    fees[i],
			EntryCost:   lines[i],
		}
		if player := mine[m.MatchID]; player != nil {
			summary.WonLots = wonLots[m.MatchID]
			summary.Spent = player.Spent
			summary.Profit = player.Profit
			summary.Rank = player.Rank
			summary.IsPractice = player.IsPractice
			summary.RatingDelta = player.RatingDelta
		}
		summaries[m.MatchID] = summary
	}
	return summaries, nil
}
