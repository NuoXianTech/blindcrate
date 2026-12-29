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

package venue

import (
	"context"
	"maps"
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

// CostLine 入场代价的一行, 展示时补充名称和图片
type CostLine struct {
	Currency string `json:"currency,omitempty"` // 与 item_id 二选一
	ItemID   uint64 `json:"item_id,omitempty"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url"`
	Amount   int64  `json:"amount"` // 货币金额或物品数量
}

// EntryLines 把入场费和额外代价转成准入检查和地图展示共用的明细。
func EntryLines(entry reward.Bundle) []CostLine {
	lines := make([]CostLine, 0, len(entry.Currencies)+len(entry.Items))
	for _, line := range entry.Currencies {
		lines = append(lines, CostLine{Currency: line.Currency, Amount: line.Amount})
	}
	for _, line := range entry.Items {
		lines = append(lines, CostLine{ItemID: line.ItemID, Amount: line.Quantity})
	}
	return lines
}

// ValueRange 玩家看到的货仓价值区间
type ValueRange struct {
	P10 int64 `json:"p10"`
	P50 int64 `json:"p50"`
	P90 int64 `json:"p90"`
}

// PveView 玩家看到的人机模式参数
type PveView struct {
	PracticeOnly bool        `json:"practice_only"`
	ValueFactor  int32       `json:"value_factor"` // 货仓价值系数, 基点
	ValueRange   ValueRange  `json:"value_range"`
	ProfitCaps   []ProfitCap `json:"profit_caps"` // 用户今天受到的每日收益上限, 不限制时为空; 任一上限达到后人机对局转为练习局
}

// VenueView 玩家看到的地图
type VenueView struct {
	Code          string               `json:"code"`
	Name          string               `json:"name"`
	Description   string               `json:"description"`
	ImageURL      string               `json:"image_url"`
	PveEnabled    bool                 `json:"pve_enabled"`
	RankedEnabled bool                 `json:"ranked_enabled"`
	BidCurrency   string               `json:"bid_currency"`
	EntryCost     []CostLine           `json:"entry_cost"`   // 开局时扣除的全部代价, 出价货币的入场费在前
	Requirements  []condition.Progress `json:"requirements"` // 每个入场条件的达成情况
	Eligible      bool                 `json:"eligible"`     // 满足全部入场条件
	Auction       AuctionRule          `json:"auction"`
	Host          HostRule             `json:"host"`        // 主持人的提示
	ValueRange    ValueRange           `json:"value_range"` // 排位模式单个拍品的价值区间, 保存地图时模拟
	Pve           PveView              `json:"pve"`
	Lots          LotsView             `json:"lots"` // 仓库的拍品数和格子大小
}

// LotsView 玩家看到的仓库: 拍品数和每种格子大小的出现比例、起拍价; 档次不公开, 只按格子大小汇总
type LotsView struct {
	Min        int32     `json:"min"`
	Max        int32     `json:"max"`
	GapSeconds int32     `json:"gap_seconds"`
	Grids      []LotGrid `json:"grids"` // 按第一次出现在档次中的顺序
}

// LotGrid 一种格子大小的拍品
type LotGrid struct {
	Grid       Grid  `json:"grid"`
	Share      int32 `json:"share"` // 拍品是这种格子大小的概率, 基点
	StartPrice int64 `json:"start_price"`
	SpeedFloor int64 `json:"speed_floor"`
}

// newLotsView 按格子大小汇总档次
func newLotsView(v *Venue) LotsView {
	view := LotsView{Min: v.Lots.Min, Max: v.Lots.Max, GapSeconds: v.Lots.GapSeconds, Grids: []LotGrid{}}
	var total int64
	for _, t := range v.Lots.Tiers {
		total += int64(t.Weight)
	}
	for _, t := range v.Lots.Tiers {
		i := slices.IndexFunc(view.Grids, func(g LotGrid) bool { return g.Grid == t.Depot.Grid })
		if i < 0 {
			view.Grids = append(view.Grids, LotGrid{Grid: t.Depot.Grid, StartPrice: t.Auction.StartPrice, SpeedFloor: t.Auction.SpeedFloor})
			i = len(view.Grids) - 1
		}
		view.Grids[i].Share += int32(int64(t.Weight) * BasisPoints / max(total, 1))
	}
	return view
}

// SlotOdds 货仓的一个档位及其掉落池的公示概率
type SlotOdds struct {
	Slot
	Odds *loot.PoolOdds `json:"odds"` // 掉落池不可用时为空
}

// VenueDetail 玩家看到的地图详情
type VenueDetail struct {
	VenueView
	LotSlots []GridOdds `json:"lot_slots"` // 仓库每种格子大小的货仓
}

// GridOdds 仓库中一种格子大小的货仓: 同一格子大小的各档次不公开名称, 按权重给出概率和档位
type GridOdds struct {
	Grid     Grid          `json:"grid"`
	Variants []VariantOdds `json:"variants"`
}

// VariantOdds 一种格子大小中的一个档次, 不含档次的代码和名称
type VariantOdds struct {
	Share int32      `json:"share"` // 这个格子大小的拍品是这一档的概率, 基点
	Slots []SlotOdds `json:"slots"`
}

// slotOdds 档位及其掉落池的公示概率, 掉落池不可用时概率为空
func slotOdds(ctx context.Context, slots []Slot) ([]SlotOdds, error) {
	list := make([]SlotOdds, len(slots))
	for i, slot := range slots {
		list[i] = SlotOdds{Slot: slot}
		odds, err := loot.QueryOdds(ctx, slot.Pool)
		if err != nil {
			switch err.Error() {
			case loot.PoolNotFound, loot.PoolDisabled, loot.PoolEmpty:
				continue
			}
			return nil, err
		}
		list[i].Odds = odds
	}
	return list, nil
}

// costNames 入场代价中货币和物品的名称和图片
type costNames struct {
	currencies map[string]string
	items      map[uint64]*item.Item
}

// resolveCosts 批量获取地图入场代价中的货币和物品
func resolveCosts(tx *gorm.DB, venues []Venue) (*costNames, error) {
	codes := map[string]struct{}{}
	itemIDs := map[uint64]struct{}{}
	for _, v := range venues {
		for _, line := range v.Entry().Currencies {
			codes[line.Currency] = struct{}{}
		}
		for _, line := range v.EntryCost.Items {
			itemIDs[line.ItemID] = struct{}{}
		}
	}

	names := &costNames{currencies: make(map[string]string, len(codes))}
	if len(codes) > 0 {
		currencies, err := wallet.CachedCurrencyMap(tx)
		if err != nil {
			return nil, err
		}
		for code := range codes {
			if currency, ok := currencies[code]; ok {
				names.currencies[code] = currency.Name
			}
		}
	}
	items, err := item.Resolve(tx, slices.Collect(maps.Keys(itemIDs)))
	if err != nil {
		return nil, err
	}
	names.items = items
	return names, nil
}

// newView 生成玩家看到的地图
func newView(tx *gorm.DB, userID uint64, v *Venue, names *costNames, caps []ProfitCap) (*VenueView, error) {
	progress, eligible, err := condition.EvaluateAll(tx, userID, v.Requirements)
	if err != nil {
		return nil, err
	}
	view := &VenueView{
		Code:          v.Code,
		Name:          v.Name,
		Description:   v.Description,
		ImageURL:      v.ImageURL,
		PveEnabled:    v.PveEnabled,
		RankedEnabled: v.RankedEnabled,
		BidCurrency:   v.BidCurrency,
		EntryCost:     EntryLines(v.Entry()),
		Requirements:  progress,
		Eligible:      eligible,
		Auction:       v.Auction,
		Host:          v.Host,
		ValueRange:    newValueRange(v.Simulation.Ranked),
		Pve: PveView{
			PracticeOnly: v.Pve.PracticeOnly,
			ValueFactor:  v.Pve.ValueFactor,
			ValueRange:   newValueRange(v.Simulation.Pve),
			ProfitCaps:   caps,
		},
		Lots: newLotsView(v),
	}
	for i := range view.EntryCost {
		line := &view.EntryCost[i]
		if line.Currency != "" {
			line.Name = names.currencies[line.Currency]
			if line.Name == "" {
				line.Name = line.Currency
			}
			continue
		}
		target := names.items[line.ItemID]
		line.Name, line.ImageURL = target.Name, target.ImageURL
	}
	return view, nil
}

// newValueRange 取模拟结果中的价值区间
func newValueRange(stats ValueStats) ValueRange {
	return ValueRange{P10: stats.P10, P50: stats.P50, P90: stats.P90}
}
