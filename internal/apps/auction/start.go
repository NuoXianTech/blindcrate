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
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"gorm.io/gorm"
)

// Start 快照地图配置, 抽出拍品数并逐个生成拍品(见 newLots), 按地图配置的权重为人机选出风格, 进入第 1 个拍品的第 1 轮出价
//
// 人机模式按地图的货仓价值系数缩放抽取次数; 多拍品时人机的带入资金在 BotCarry × [人机带入下限, 100%] 内随机。
// 掉落池已不可用或摆不下、人机风格已不可用时开局失败。
func (vm *venueMode) Start(tx *gorm.DB, m *match.Match, players []match.Player) (*match.Phase, error) {
	v := vm.venue
	balance, err := settings.Balance.Get(tx.Statement.Context)
	if err != nil {
		return nil, err
	}
	a := &Match{
		MatchID: m.ID,
		Venue: Snapshot{
			Code:        v.Code,
			Name:        v.Name,
			BidCurrency: v.BidCurrency,
			Auction:     v.Auction,
			Consumables: v.Consumables,
			Host:        v.Host,
			GapSeconds:  v.Lots.GapSeconds,
			HypeDecay:   int32(balance.HypeLotDecay),
			TierNames:   map[string]string{},
		},
		Lot: 1,
	}
	if vm.kind != venue.ModeRanked && slices.ContainsFunc(players, func(p match.Player) bool { return p.AgentTokenID != 0 }) {
		cfg, err := settings.Agent.Load(tx)
		if err != nil {
			return nil, err
		}
		a.Venue.Auction.RoundSeconds = max(a.Venue.Auction.RoundSeconds, cfg.RoundSeconds)
	}
	for _, t := range v.Lots.Tiers {
		a.Venue.TierNames[t.Code] = t.Name
	}
	lots, items, err := vm.newLots(tx, m.ID)
	if err != nil {
		return nil, err
	}
	a.LotCount = int32(len(lots))
	if err := tx.Create(a).Error; err != nil {
		return nil, err
	}
	if err := tx.Create(&lots).Error; err != nil {
		return nil, err
	}
	if err := tx.Create(&items).Error; err != nil {
		return nil, err
	}
	if err := startHost(tx, a, &lots[0], lotItems(items, 1)); err != nil {
		return nil, err
	}

	botCount := 0
	for _, player := range players {
		if player.IsBot() {
			botCount++
		}
	}
	personas, err := bot.Assign(tx, v.Bots.Weights(vm.kind), botCount)
	if err != nil {
		return nil, fmt.Errorf("auction: assign bot personas of venue %s failed: %w", v.Code, err)
	}
	var bots []Player
	for _, player := range players {
		if !player.IsBot() {
			if err := tx.Model(&Player{}).Where("match_id = ? AND user_id = ?", m.ID, player.UserID).Update("seat", player.Seat).Error; err != nil {
				return nil, err
			}
			continue
		}
		carry := v.Auction.BotBudget()
		if !v.Lots.Single() {
			floor := int64(balance.BotCarryFloor)
			carry = max(carry*(floor+rand.Int64N(venue.BasisPoints-floor+1))/venue.BasisPoints, v.Auction.StartPrice)
		}
		bots = append(bots, Player{
			MatchID: m.ID,
			Seat:    player.Seat,
			Persona: personas[len(bots)],
			Seed:    rand.Int64(),
			Carry:   carry,
		})
	}
	if len(bots) > 0 {
		if err := tx.Create(&bots).Error; err != nil {
			return nil, err
		}
	}

	match.AfterCommit(tx, func(ctx context.Context) { pushViews(ctx, m.ID) })
	rule := lots[0].Rule(&a.Venue.Auction)
	return biddingPhase(&rule, 1), nil
}

// newLots 生成仓库的全部拍品和藏品: 抽出拍品数, 每个拍品按权重抽一种档次生成货仓, 公示概率按格子大小推断(见 publicLots),
// 金额取档次按格子大小推导的; 每个拍品抽好每件藏品在第几轮扫出轮廓(见 outlineRounds), 按位置排出扫描顺序并快照扫描时长
func (vm *venueMode) newLots(tx *gorm.DB, matchID uint64) ([]Lot, []DepotItem, error) {
	v := vm.venue
	valueFactor := int32(venue.BasisPoints)
	if economyMode(vm.kind) == venue.ModePve {
		valueFactor = v.Pve.ValueFactor
	}
	lineup, err := venue.NewLineup(tx, v)
	if err != nil {
		return nil, nil, fmt.Errorf("auction: load depot rules of venue %s failed: %w", v.Code, err)
	}
	tiers := v.Lots.Tiers
	public := publicLots(tiers, venueLineup{lineup}, valueFactor)
	scanDurations, err := item.ScanDurations(tx)
	if err != nil {
		return nil, nil, err
	}

	count := lineup.Count()
	lots := make([]Lot, count)
	var rows []DepotItem
	for i := range lots {
		k := lineup.Pick()
		tier := lineup.Tier(k)
		depot, err := tier.Generate(valueFactor)
		if err != nil {
			return nil, nil, fmt.Errorf("auction: generate depot of venue %s failed: %w", v.Code, err)
		}
		t := &tiers[k].Auction
		lots[i] = Lot{
			MatchID:    matchID,
			LotNo:      int32(i + 1),
			Tier:       tiers[k].Code,
			Grid:       tiers[k].Depot.Grid,
			Odds:       public[k].odds,
			StartPrice: t.StartPrice,
			SpeedFloor: t.SpeedFloor,
			Value:      depot.Value,
			PieceCount: int32(len(depot.Pieces)),
			Contenders: []int16{},
		}
		if i == 0 {
			lots[i].FirstRound = 1
		}

		outlined := outlineRounds(len(depot.Pieces), &v.Auction, rand.Int64N)
		scanOrder := scanOrders(depot.Pieces)
		for j, piece := range depot.Pieces {
			target := tier.Item(piece.ItemID)
			rows = append(rows, DepotItem{
				MatchID:      matchID,
				LotNo:        int32(i + 1),
				OutlineRound: outlined[j],
				ScanOrder:    scanOrder[j],
				ScanMs:       scanDurations[piece.Quality],
				ItemID:       piece.ItemID,
				Name:         target.Name,
				ImageURL:     target.ImageURL,
				Quality:      piece.Quality,
				Width:        piece.Width,
				Height:       piece.Height,
				X:            piece.X,
				Y:            piece.Y,
				SellCurrency: piece.SellCurrency,
				SellPrice:    piece.SellPrice,
			})
		}
	}
	return lots, rows, nil
}
