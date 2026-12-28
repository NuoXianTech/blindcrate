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
	"errors"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// VenueInfo 对局中展示的地图参数, 来自开局时的快照; 每个拍品的起拍价等见 LotView
type VenueInfo struct {
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	BidCurrency    string   `json:"bid_currency"`
	RoundSeconds   int32    `json:"round_seconds"` // 每轮出价时长，秒
	Rounds         int32    `json:"rounds"`        // 每个拍品的轮数
	QuickWin       []int32  `json:"quick_win"`     // 前 Rounds-1 轮的速胜倍率, 基点
	MaxExtraRounds int32    `json:"max_extra_rounds"`
	EntryFee       int64    `json:"entry_fee"`     // 入场费等以下字段见 venue.AuctionRule
	MaxCarry       int64    `json:"max_carry"`     // 带入资金上限
	LeadDiscount   int32    `json:"lead_discount"` // 领先折让, 基点
	PreviewRate    int32    `json:"preview_rate"`  // 首轮扫描比例, 基点: 每个拍品的第 1 轮每件藏品按这个概率扫出轮廓, 至少一件
	RescanEvery    int32    `json:"rescan_every"`  // 每隔几轮再扫描一次, 0 表示不再扫描, 见 venue.AuctionRule
	RescanRate     int32    `json:"rescan_rate"`   // 再次扫描比例, 基点: 每次再扫描时还没扫出的每件藏品按这个概率扫出轮廓
	MaxUses        int32    `json:"max_uses"`      // 这个模式每局(整个仓库)最多使用几个道具, 0 表示不能用
	AllowedItems   []uint64 `json:"allowed_items"` // 可以用的道具, 为空表示所有对局中可用的道具
	GapSeconds     int32    `json:"gap_seconds"`   // 拍品开箱后停留多久进入下一个
}

// Footprint 扫出轮廓的一件藏品占的格子, 不包含品质、名称、回收价和扫描顺序, 以位置(X, Y)区分
type Footprint struct {
	X      int16 `json:"x"`
	Y      int16 `json:"y"`
	Width  int16 `json:"width"`
	Height int16 `json:"height"`
	Round  int32 `json:"round"` // 在拍品的第几轮扫出, 第 1 轮为首轮扫描, 之后为再次扫描
}

// SelfView 自己在这局中的状态
type SelfView struct {
	Seat        int16         `json:"seat"`
	IsPractice  bool          `json:"is_practice"`
	EntryFee    int64         `json:"entry_fee"`    // 实际扣除的出价货币的入场费, 练习局和已退还时为 0
	EntryCost   []reward.Line `json:"entry_cost"`   // 实际扣除的其余入场代价, 同上为空
	Carry       int64         `json:"carry"`        // 带入资金
	Spent       int64         `json:"spent"`        // 已拿下的拍品的成交价之和
	Remaining   int64         `json:"remaining"`    // 剩余资金, 当前拍品出价的上限
	Bid         int64         `json:"bid"`          // 当前拍品的出价, 0 表示还没出过价
	Submitted   bool          `json:"submitted"`    // 本轮是否已出价
	CanBid      bool          `json:"can_bid"`      // 现在是否可以出价; 剩余资金不够当前拍品的起拍价时不能
	Uses        []UseView     `json:"uses"`         // 自己用过的道具和得到的情报, 按使用顺序, 含之前的拍品
	UsesLeft    int32         `json:"uses_left"`    // 本局还能用几个道具, 练习局为 0; 不考虑阶段和轮次
	Profit      int64         `json:"profit"`       // 仓库结算后拿下的拍品的盈亏, 出价货币, 名次按它排; 整场的盈亏还要减去 EntryFee; 练习局按正式局计算
	Rank        int16         `json:"rank"`         // 仓库结算后的名次, 全部流拍时为 0
	RatingDelta int32         `json:"rating_delta"` // 段位分的变化, 只有排位且至少成交一个拍品时有
	Rating      int32         `json:"rating"`       // 结算后的段位分, 同上
}

// UseView 自己用过的一个道具
type UseView struct {
	LotNo     int32     `json:"lot_no"`
	Round     int32     `json:"round"`
	ItemID    uint64    `json:"item_id"`
	Name      string    `json:"name"`   // 使用时的物品名称
	Effect    string    `json:"effect"` // 效果代码, 前端按它展示 Result
	Result    Intel     `json:"result"`
	CreatedAt time.Time `json:"created_at"`
}

// UseCount 拍品开箱后公开的一个座位在这个拍品上用某种道具的个数
type UseCount struct {
	ItemID uint64 `json:"item_id"`
	Name   string `json:"name"`
	Count  int32  `json:"count"`
}

// SeatResult 拍品开箱后公开的一个座位的出价
type SeatResult struct {
	Seat int16      `json:"seat"`
	Bid  int64      `json:"bid"`  // 最后的出价, 0 表示没出过价
	Uses []UseCount `json:"uses"` // 在这个拍品上用过的道具, 按第一次使用的顺序, 不公开得到的情报
}

// PublicBid 公开的一次出价: 拍品的前 N-1 轮结束后公开, 最后一轮和加轮在拍品结算后公开
type PublicBid struct {
	Round  int32 `json:"round"` // 仓库内的轮次
	Seat   int16 `json:"seat"`
	Amount int64 `json:"amount"` // 0 表示不加价
}

// PieceView 开箱后公开的一件藏品
type PieceView struct {
	ItemID       uint64 `json:"item_id"`
	Name         string `json:"name"`
	ImageURL     string `json:"image_url"`
	Quality      int16  `json:"quality"`
	Width        int16  `json:"width"`
	Height       int16  `json:"height"`
	X            int16  `json:"x"`
	Y            int16  `json:"y"`
	SellCurrency string `json:"sell_currency"`
	SellPrice    int64  `json:"sell_price"` // 开局时的回收价
	ScanOrder    int32  `json:"scan_order"` // 开箱时扫描的顺序, 从 1 开始
	ScanMs       int32  `json:"scan_ms"`    // 扫描这件的时长, 毫秒
}

// LotView 公开的一个拍品: 格子大小和金额开局时公开, 轮廓开拍后按轮次公开, 价值、藏品和每个座位的出价开箱后公开, 档次仓库结束后公开
type LotView struct {
	LotNo      int32        `json:"lot_no"`
	Grid       venue.Grid   `json:"grid"`
	StartPrice int64        `json:"start_price"`
	SpeedFloor int64        `json:"speed_floor"` // 速胜下限
	FirstRound int32        `json:"first_round"` // 开拍时的轮次, 还没开拍时为 0
	Footprints []Footprint  `json:"footprints"`  // 到当前轮为止扫出轮廓的藏品占的格子, 按位置从上到下、从左到右; 件数开箱前不公开
	Contenders []int16      `json:"contenders"`  // 加轮时可以出价的座位, 为空表示所有人
	Bids       []PublicBid  `json:"bids"`        // 已公开的出价, 按轮次和座位
	Outcome    string       `json:"outcome"`     // 结算前为空, 之后为 sold、unsold 或 cancelled
	WinnerSeat int16        `json:"winner_seat"` // 没有成交时为 0
	Price      int64        `json:"price"`
	Value      int64        `json:"value"`     // 货仓价值, 开箱后公开
	Tier       string       `json:"tier"`      // 档次名称, 仓库结束后公开
	Pieces     []PieceView  `json:"pieces"`    // 开箱后公开, 按扫描顺序
	Seats      []SeatResult `json:"seats"`     // 开箱后公开, 按座位号排序
	ScanFrom   *time.Time   `json:"scan_from"` // 开始扫描的时间, 即结算时间; 按已过去的时间和每件的扫描时长算出扫描进度
}

// WarehouseSeat 仓库结束后公开的一个座位的成绩
type WarehouseSeat struct {
	Seat   int16 `json:"seat"`
	Carry  int64 `json:"carry"`
	Spent  int64 `json:"spent"`
	Profit int64 `json:"profit"` // 拿下的拍品的价值 - 成交价
	Rank   int16 `json:"rank"`
}

// WarehouseView 仓库结束后公开的成绩
type WarehouseView struct {
	Outcome string          `json:"outcome"` // sold(至少成交一个拍品)、unsold 或 cancelled
	Seats   []WarehouseSeat `json:"seats"`   // 按座位号排序
}

// PublicView 一局暗拍中所有人都看得到的部分
type PublicView struct {
	Mode        string         `json:"mode"`
	Status      string         `json:"status"`
	Phase       string         `json:"phase"`
	Round       int32          `json:"round"`     // 仓库内的轮次, 从 1 开始连续编号
	LotRound    int32          `json:"lot_round"` // 当前拍品的第几轮
	PhaseEndsAt *time.Time     `json:"phase_ends_at"`
	Version     int64          `json:"version"` // 与对局的 version 一致, 客户端只采用 version 更大的推送
	Venue       VenueInfo      `json:"venue"`
	LotCount    int32          `json:"lot_count"`
	Lot         int32          `json:"lot"`       // 当前拍品的序号, 从 1 开始
	Lots        []LotView      `json:"lots"`      // 按序号
	Host        *HostView      `json:"host"`      // 主持人, 没有主持人提示时为空
	Warehouse   *WarehouseView `json:"warehouse"` // 仓库结束后才有
}

// AuctionView 玩家看到的一局暗拍
type AuctionView struct {
	PublicView
	MatchID match.PublicID `json:"match_id" swaggertype:"string"` // 22 位 Base64URL 对局编号
	Self    SelfView       `json:"self"`
}

// AdminView 管理员看到的一局暗拍: 公开部分和每个拍品、每个座位的暗拍数据
type AdminView struct {
	PublicView
	MatchID uint64   `json:"match_id"`
	LotRows []Lot    `json:"lot_rows"` // 全部拍品, 含档次代码、价值和件数
	Players []Player `json:"players"`  // 按座位号排序
	Uses    []Use    `json:"uses"`     // 全部座位用过的道具和得到的情报, 按使用顺序
}

// view 以 viewerID 的视角查看, 不是这局的真人玩家时返回 nil
func (st *state) view(viewerID uint64, items []DepotItem, uses []Use) *AuctionView {
	return st.playerView(viewerID, st.publicView(items, uses), uses)
}

// playerView 把预构建好的 PublicView 与 viewerID 的私有状态拼成玩家视角, 广播给多名真人时可复用同一份 PublicView
func (st *state) playerView(viewerID uint64, pub PublicView, uses []Use) *AuctionView {
	var self *Player
	entry := []reward.Line{}
	for i := range st.players {
		if viewerID != 0 && st.players[i].UserID == viewerID {
			self = &st.players[i]
			if i < len(st.entry) {
				entry = st.entry[i]
			}
		}
	}
	if self == nil {
		return nil
	}
	m := st.match
	submitted := st.submitted[self.Seat]
	fee, _ := splitEntry(self.EntryCost, st.auction.Venue.BidCurrency)
	view := &AuctionView{
		PublicView: pub,
		MatchID:    m.PublicID,
		Self: SelfView{
			Seat:       self.Seat,
			IsPractice: self.IsPractice,
			EntryFee:   fee,
			EntryCost:  entry,
			Carry:      self.Carry,
			Spent:      self.Spent,
			Remaining:  self.Remaining(),
			Bid:        self.Bid,
			Submitted:  submitted,
			CanBid:     m.Status == match.StatusPlaying && m.Phase == PhaseBidding && st.canBid(self) && !submitted,
			Uses:       []UseView{},
		},
	}
	for _, use := range uses {
		if use.Seat == self.Seat {
			view.Self.Uses = append(view.Self.Uses, UseView{LotNo: use.LotNo, Round: use.Round, ItemID: use.ItemID, Name: use.Name, Effect: use.Effect, Result: use.Result, CreatedAt: use.CreatedAt})
		}
	}
	if !self.IsPractice {
		view.Self.UsesLeft = max(view.Venue.MaxUses-int32(len(view.Self.Uses)), 0)
	}
	if st.auction.Outcome != "" {
		view.Self.Profit, view.Self.Rank, view.Self.RatingDelta, view.Self.Rating = self.Profit, self.Rank, self.RatingDelta, self.Rating
	}
	return view
}

// publicView 所有人都看得到的部分
func (st *state) publicView(items []DepotItem, uses []Use) PublicView {
	m, a := st.match, &st.auction
	rule := &a.Venue.Auction
	ended := a.Outcome != ""
	view := PublicView{
		Mode:        m.Mode,
		Status:      m.Status,
		Phase:       m.Phase,
		Round:       m.Round,
		LotRound:    st.lot.Round(m.Round),
		PhaseEndsAt: m.PhaseEndsAt,
		Version:     m.Version,
		Venue: VenueInfo{
			Code:           a.Venue.Code,
			Name:           a.Venue.Name,
			BidCurrency:    a.Venue.BidCurrency,
			Rounds:         rule.Rounds,
			RoundSeconds:   rule.RoundSeconds,
			QuickWin:       rule.QuickWin,
			MaxExtraRounds: rule.MaxExtraRounds,
			EntryFee:       rule.EntryFee,
			MaxCarry:       rule.MaxCarry,
			LeadDiscount:   rule.LeadDiscount,
			PreviewRate:    rule.PreviewRate,
			RescanEvery:    rule.RescanEvery,
			RescanRate:     rule.RescanRate,
			MaxUses:        a.Venue.Consumables.MaxPerMatch(st.kind()),
			AllowedItems:   a.Venue.Consumables.Allowed,
			GapSeconds:     a.Venue.GapSeconds,
		},
		LotCount: a.LotCount,
		Lot:      a.Lot,
		Lots:     make([]LotView, len(st.lots)),
		Host:     hostView(a, st.hints, st.hypes, ended),
	}
	for i := range st.lots {
		view.Lots[i] = st.lotView(&st.lots[i], lotItems(items, st.lots[i].LotNo), lotUses(uses, st.lots[i].LotNo), ended)
	}
	if !ended {
		return view
	}
	view.Warehouse = &WarehouseView{Outcome: a.Outcome, Seats: make([]WarehouseSeat, len(st.players))}
	for i, p := range st.players {
		view.Warehouse.Seats[i] = WarehouseSeat{Seat: p.Seat, Carry: p.Carry, Spent: p.Spent, Profit: st.wonProfit(p.Seat), Rank: p.Rank}
	}
	return view
}

// lotRounds 拍品 lot 已经进行到第几轮(拍品内): 当前拍品为当前轮次, 之前的拍品为它结束时的轮次
func (st *state) lotRounds(lot *Lot) int32 {
	last := st.match.Round
	for i := range st.lots {
		if next := &st.lots[i]; next.LotNo == lot.LotNo+1 && next.FirstRound > 0 {
			last = next.FirstRound - 1
		}
	}
	return lot.Round(last)
}

// lotView 一个拍品的公开部分; ended 为仓库是否已结束
func (st *state) lotView(lot *Lot, items []DepotItem, uses []Use, ended bool) LotView {
	view := LotView{
		LotNo:      lot.LotNo,
		Grid:       lot.Grid,
		StartPrice: lot.StartPrice,
		SpeedFloor: lot.SpeedFloor,
		FirstRound: lot.FirstRound,
		Footprints: []Footprint{},
		Contenders: lot.Contenders,
		Bids:       []PublicBid{},
		Outcome:    lot.Outcome,
		WinnerSeat: lot.WinnerSeat,
		Price:      lot.Price,
	}
	if lot.FirstRound == 0 {
		return view
	}
	view.Footprints = visibleOutlines(outlines(items), st.lotRounds(lot))
	settled := lot.Outcome != ""
	// 前 N-1 轮结束后公开, 结算后全部公开
	shownBefore := publicBefore(st.match.Round, lot.FirstRound, st.auction.Venue.Auction.Rounds)
	for _, b := range st.bids {
		if b.LotNo == lot.LotNo && (settled || b.Round < shownBefore) {
			view.Bids = append(view.Bids, PublicBid{Round: b.Round, Seat: b.Seat, Amount: b.Amount})
		}
	}
	if ended {
		view.Tier = st.auction.Venue.TierNames[lot.Tier]
	}
	if !settled {
		return view
	}

	view.Value, view.ScanFrom = lot.Value, lot.SettledAt
	view.Pieces = make([]PieceView, len(items))
	for i, it := range items {
		view.Pieces[i] = PieceView{
			ItemID:       it.ItemID,
			Name:         it.Name,
			ImageURL:     it.ImageURL,
			Quality:      it.Quality,
			Width:        it.Width,
			Height:       it.Height,
			X:            it.X,
			Y:            it.Y,
			SellCurrency: it.SellCurrency,
			SellPrice:    it.SellPrice,
			ScanOrder:    it.ScanOrder,
			ScanMs:       it.ScanMs,
		}
	}
	view.Seats = make([]SeatResult, len(st.players))
	for i, p := range st.players {
		view.Seats[i] = SeatResult{Seat: p.Seat, Uses: useCounts(uses, p.Seat)}
		for _, b := range st.bids {
			if b.LotNo == lot.LotNo && b.Seat == p.Seat {
				view.Seats[i].Bid = max(view.Seats[i].Bid, b.Amount)
			}
		}
	}
	return view
}

// outlines 会扫出轮廓的藏品占的格子, 带扫出的轮次, 与 items 的顺序相同; 不能直接给玩家, 见 visibleOutlines
func outlines(items []DepotItem) []Footprint {
	var list []Footprint
	for _, it := range items {
		if it.OutlineRound > 0 {
			list = append(list, Footprint{X: it.X, Y: it.Y, Width: it.Width, Height: it.Height, Round: it.OutlineRound})
		}
	}
	return list
}

// visibleOutlines 拍品的第 round 轮已经扫出轮廓的藏品占的格子, 与 list 的顺序相同
func visibleOutlines(list []Footprint, round int32) []Footprint {
	return visibleOutlinesInto([]Footprint{}, list, round)
}

// visibleOutlinesInto 同 visibleOutlines, 复用 dst 切片避免反复分配
func visibleOutlinesInto(dst, list []Footprint, round int32) []Footprint {
	dst = dst[:0]
	for _, f := range list {
		if f.Round <= round {
			dst = append(dst, f)
		}
	}
	return dst
}

// useCounts 座位 seat 用过的各种道具的个数, 按第一次使用的顺序
func useCounts(uses []Use, seat int16) []UseCount {
	counts := []UseCount{}
	for _, use := range uses {
		if use.Seat != seat {
			continue
		}
		i := slices.IndexFunc(counts, func(c UseCount) bool { return c.ItemID == use.ItemID })
		if i < 0 {
			counts = append(counts, UseCount{ItemID: use.ItemID, Name: use.Name})
			i = len(counts) - 1
		}
		counts[i].Count++
	}
	return counts
}

// loadItems 拍品 lotNo 里的藏品, 按扫描顺序; lotNo 为 0 时为全部拍品的, 按序号和扫描顺序
func loadItems(tx *gorm.DB, matchID uint64, lotNo int32) ([]DepotItem, error) {
	query := tx.Where("match_id = ?", matchID)
	if lotNo > 0 {
		query = query.Where("lot_no = ?", lotNo)
	}
	var items []DepotItem
	if err := query.Order("lot_no, scan_order").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// lotItems items 中拍品 lotNo 的藏品
func lotItems(items []DepotItem, lotNo int32) []DepotItem {
	var out []DepotItem
	for _, it := range items {
		if it.LotNo == lotNo {
			out = append(out, it)
		}
	}
	return out
}

// lotUses uses 中用在拍品 lotNo 上的
func lotUses(uses []Use, lotNo int32) []Use {
	var out []Use
	for _, use := range uses {
		if use.LotNo == lotNo {
			out = append(out, use)
		}
	}
	return out
}

// loadDetails 读出展示用的全部藏品、用掉的道具、出价记录、提示、热度变动和入场代价的名称
//
// preloadedItems 非 nil 时直接复用(藏品开局后不可变); 禁用道具或无主持人时跳过无意义的空表查询,
// 出价阶段同步从已加载的 st.bids 推导本轮已出价座位, 避免 loadState 重复查表。
func (st *state) loadDetails(tx *gorm.DB, preloadedItems []DepotItem) ([]DepotItem, []Use, error) {
	var (
		items []DepotItem
		uses  []Use
		err   error
	)
	if preloadedItems != nil {
		items = preloadedItems
	} else {
		if items, err = loadItems(tx, st.match.ID, 0); err != nil {
			return nil, nil, err
		}
	}
	if st.auction.Venue.Consumables.MaxPerMatch(st.kind()) > 0 {
		if uses, err = loadUses(tx, st.match.ID); err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Where("match_id = ?", st.match.ID).Order("round, seat").Find(&st.bids).Error; err != nil {
		return nil, nil, err
	}
	if st.match.Phase == PhaseBidding {
		clear(st.submitted)
		for _, b := range st.bids {
			if b.Round == st.match.Round {
				st.submitted[b.Seat] = true
			}
		}
	}
	if st.auction.Host != "" {
		if st.hints, st.hypes, err = loadHost(tx, st.match.ID); err != nil {
			return nil, nil, err
		}
	}
	rests := make([]reward.Bundle, len(st.players))
	for i, p := range st.players {
		_, rests[i] = splitEntry(p.EntryCost, st.auction.Venue.BidCurrency)
	}
	if st.entry, err = entryLines(tx, rests); err != nil {
		return nil, nil, err
	}
	return items, uses, nil
}

// queryState 读出一局暗拍的状态、藏品和用掉的道具, 对局不存在或不是暗拍时返回 match.MatchNotFound
func queryState(ctx context.Context, matchID uint64) (*state, []DepotItem, []Use, error) {
	tx := db.DB(ctx)
	var m match.Match
	if err := m.Exact(tx, matchID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, fault.NotFound(match.MatchNotFound)
		}
		return nil, nil, nil, err
	}
	return queryStateWithItems(tx, &m, nil)
}

// queryStateWithItems 从已读取的对局加载暗拍详情, preloadedItems 非 nil 时复用已读取的藏品。
func queryStateWithItems(tx *gorm.DB, m *match.Match, preloadedItems []DepotItem) (*state, []DepotItem, []Use, error) {
	st, err := loadStateCore(tx, m, false)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil, fault.NotFound(match.MatchNotFound)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	items, uses, err := st.loadDetails(tx, preloadedItems)
	if err != nil {
		return nil, nil, nil, err
	}
	return st, items, uses, nil
}

// QueryAuction 获取用户参与的一局暗拍, 对局不存在、不是暗拍或用户不是该局的真人玩家时返回 match.MatchNotFound
func QueryAuction(ctx context.Context, userID uint64, matchID match.PublicID) (*AuctionView, error) {
	return queryAuctionWithItems(ctx, userID, matchID, nil)
}

// queryAuctionWithItems 同 QueryAuction, 允许复用同一请求中已读取的不可变货仓藏品
func queryAuctionWithItems(ctx context.Context, userID uint64, matchID match.PublicID, preloadedItems []DepotItem) (*AuctionView, error) {
	tx := db.DB(ctx)
	var m match.Match
	if err := m.ForPlayer(tx, userID, matchID); err != nil {
		return nil, err
	}
	st, items, uses, err := queryStateWithItems(tx, &m, preloadedItems)
	if err != nil {
		return nil, err
	}
	view := st.view(userID, items, uses)
	if view == nil {
		return nil, fault.NotFound(match.MatchNotFound)
	}
	return view, nil
}

// QueryAdminAuction 管理员查看一局暗拍, 对局不存在或不是暗拍时返回 match.MatchNotFound
func QueryAdminAuction(ctx context.Context, matchID uint64) (*AdminView, error) {
	st, items, uses, err := queryState(ctx, matchID)
	if err != nil {
		return nil, err
	}
	view := &AdminView{MatchID: st.match.ID, PublicView: st.publicView(items, uses), LotRows: st.lots, Players: st.players, Uses: uses}
	view.Host = hostView(&st.auction, st.hints, st.hypes, true)
	return view, nil
}
