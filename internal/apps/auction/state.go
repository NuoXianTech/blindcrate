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
	"fmt"

	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"gorm.io/gorm"
)

// state 一局暗拍的当前状态, 在锁定对局的事务中读出后修改
type state struct {
	match      *match.Match
	auction    Match
	lots       []Lot           // 按序号排序
	lot        *Lot            // 当前拍品, lots 中的一个
	players    []Player        // 按座位号排序
	submitted  map[int16]bool  // 本轮已出价的座位
	hints      []HostHint      // 主持人的提示, 只有展示时读出, 见 loadDetails
	hypes      []HypeEvent     // 热度的变动, 同上
	bids       []Bid           // 全部出价记录, 同上
	entry      [][]reward.Line // 各座位出价货币以外的入场代价, 同 players 的顺序, 同上
	lotItemsNo int32           // lotItems 对应的拍品序号, 0 表示未缓存
	lotItems   []DepotItem     // 当前拍品的藏品缓存, 供同事务内 lotSpec / hint / grantDepot / lotScanDuration 复用
	lotHintsNo int32           // lotHints 对应的拍品序号, 0 表示未缓存
	lotHints   []HostHint      // 当前拍品已给出的提示缓存, hint 写入时同步追加
	callerID   uint64          // 触发 advance 的发起人, 非 0 时 pushViewsExcept 跳过对其重复推送并捕获其视角
	callerView **AuctionView   // 供 PlaceBid 接收 pushViewsExcept 构建好的发起人视角
}

// loadState 读出对局的暗拍状态(含出价阶段本轮已出价座位), 不是暗拍的对局返回 gorm.ErrRecordNotFound
func loadState(tx *gorm.DB, m *match.Match) (*state, error) {
	return loadStateCore(tx, m, true)
}

// playersWithRank 只在展示结算结果和对局历史时关联座位, 出价过程中不查名次。
func playersWithRank(tx *gorm.DB) *gorm.DB {
	return tx.Select("auction_players.*, mp.rank AS match_rank").
		Joins("LEFT JOIN match_players mp ON mp.match_id = auction_players.match_id AND mp.seat = auction_players.seat")
}

// loadStateCore 读出对局的暗拍核心状态; loadSubmitted 为 false 时由后续 loadDetails 从 st.bids 推导 submitted
func loadStateCore(tx *gorm.DB, m *match.Match, loadSubmitted bool) (*state, error) {
	st := &state{match: m, submitted: map[int16]bool{}}
	if err := tx.Where("match_id = ?", m.ID).First(&st.auction).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("match_id = ?", m.ID).Order("lot_no").Find(&st.lots).Error; err != nil {
		return nil, err
	}
	if int(st.auction.Lot) > len(st.lots) || st.auction.Lot < 1 {
		return nil, fmt.Errorf("auction: lot %d of match %d not found", st.auction.Lot, m.ID)
	}
	st.lot = &st.lots[st.auction.Lot-1]
	players := tx.Where("auction_players.match_id = ?", m.ID)
	if st.auction.SettledAt != nil {
		players = playersWithRank(players)
	}
	if err := players.Order("auction_players.seat").Find(&st.players).Error; err != nil {
		return nil, err
	}
	if loadSubmitted && m.Phase == PhaseBidding {
		var seats []int16
		if err := tx.Model(&Bid{}).Where("match_id = ? AND round = ?", m.ID, m.Round).Pluck("seat", &seats).Error; err != nil {
			return nil, err
		}
		for _, seat := range seats {
			st.submitted[seat] = true
		}
	}
	return st, nil
}

// currentLotItems 读取并缓存当前拍品的藏品, 避免同事务内 lotSpec、hint、grantDepot 与 scanDuration 重复查库
func (st *state) currentLotItems(tx *gorm.DB) ([]DepotItem, error) {
	lotNo := st.lot.LotNo
	if st.lotItemsNo == lotNo {
		return st.lotItems, nil
	}
	items, err := loadItems(tx, st.match.ID, lotNo)
	if err != nil {
		return nil, err
	}
	st.lotItemsNo, st.lotItems = lotNo, items
	return items, nil
}

// currentLotHints 读取并缓存当前拍品已给出的提示, 避免同事务内 lotSpec 与 hint 重复查库
func (st *state) currentLotHints(tx *gorm.DB) ([]HostHint, error) {
	lotNo := st.lot.LotNo
	if st.lotHintsNo == lotNo {
		return st.lotHints, nil
	}
	hints, err := loadHints(tx, st.match.ID, lotNo)
	if err != nil {
		return nil, err
	}
	st.lotHintsNo, st.lotHints = lotNo, hints
	return hints, nil
}

// player 按座位号获取玩家, 没有时返回 nil
func (st *state) player(seat int16) *Player {
	for i := range st.players {
		if st.players[i].Seat == seat {
			return &st.players[i]
		}
	}
	return nil
}

// rule 当前拍品的拍卖参数
func (st *state) rule() venue.AuctionRule {
	return st.lot.Rule(&st.auction.Venue.Auction)
}

// warehouse 各座位和热度在推进规则中的局面, 与 players 的顺序相同; 还没有进入拍品, 见 warehouse.openLot 和 warehouse.resumeLot
func (st *state) warehouse() *warehouse {
	a := &st.auction
	s := &warehouse{
		Seats:     make([]seat, len(st.players)),
		Hosted:    a.Host != "",
		Hype:      a.Hype,
		HypeDecay: int64(a.Venue.HypeDecay),
		Round:     st.match.Round,
	}
	for i := range st.players {
		p := &st.players[i]
		s.Seats[i] = seat{Seat: p.Seat, Human: p.UserID != 0, Carry: p.Remaining(), Bid: p.Bid, Estimate: p.Estimate, Seed: p.Seed}
		if p.BidAt != nil {
			s.Seats[i].BidAt = *p.BidAt
		}
	}
	return s
}
