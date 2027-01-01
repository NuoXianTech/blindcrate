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

package shop

import (
	"context"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// ItemView 玩家看到的商品
type ItemView struct {
	UpdatedAt     time.Time      `json:"-" swaggerignore:"true"`
	Code          string         `json:"code"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	ImageURL      string         `json:"image_url"`
	Tab           string         `json:"tab"`
	Goods         []reward.Line  `json:"goods"`          // 一份商品
	Price         []reward.Line  `json:"price"`          // 一份的价格, 为空时免费
	OriginalPrice []reward.Line  `json:"original_price"` // 原价, 为空时不展示
	Requirements  *engine.Result `json:"requirements"`   // 每个购买条件的达成情况
	Eligible      bool           `json:"eligible"`       // 满足购买条件
	Limits        []LimitView    `json:"limits"`         // 设置了的限购和已购买的份数
	Stock         *int64         `json:"stock"`          // 全服剩余库存, 为空时不限
	EndsAt        *time.Time     `json:"ends_at"`        // 下架时间, 为空时不限
	MaxQuantity   int64          `json:"max_quantity"`   // 当前余额、支付物品、库存、限购及单次变动上限允许购买的最大份数
}

// LimitView 一种限购和用户已购买的份数
type LimitView struct {
	Type   string `json:"type"` // total、daily 或 season
	Limit  int64  `json:"limit"`
	Bought int64  `json:"bought"` // 赛季限购在没有进行中的赛季时为 0, 此时不能购买
}

// QueryItems 获取当前上架的商品, 按排序值和 ID 排列, 附带用户对购买条件的达成情况和已购买的份数
func QueryItems(ctx context.Context, userID uint64) ([]ItemView, error) {
	tx := db.DB(ctx)
	now := time.Now()
	all, err := loadEnabledShopItems(tx)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(all))
	for _, it := range all {
		if it.OnShelf(now) {
			items = append(items, cloneShopItem(it))
		}
	}
	views := make([]ItemView, len(items))
	if len(items) == 0 {
		return views, nil
	}
	if err := overlayLiveStock(tx, items); err != nil {
		return nil, err
	}

	bundles := make([]reward.Bundle, 0, len(items)*3)
	reqGroups := make([]condition.Rule, len(items))
	for i, it := range items {
		bundles = append(bundles, it.Goods, it.Price, it.OriginalPrice)
		reqGroups[i] = it.Requirements
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	current, err := season.Current(tx, now)
	if err != nil {
		return nil, err
	}
	bought, err := queryBought(tx, userID, items, now, current)
	if err != nil {
		return nil, err
	}
	resources, err := queryPurchaseResources(tx, userID, items)
	if err != nil {
		return nil, err
	}
	batchRules, err := condition.Prepare(tx, userID, condition.Purchase, now, reqGroups)
	if err != nil {
		return nil, err
	}

	for i := range items {
		it := &items[i]
		progress, err := batchRules.Explain(i)
		if err != nil {
			return nil, err
		}
		limits := []LimitView{}
		metric := Metric(it.Code)
		for _, lp := range limitPeriods(it, now, current) {
			limits = append(limits, LimitView{
				Type:   lp.Type,
				Limit:  lp.Limit,
				Bought: bought[stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric}],
			})
		}
		views[i] = ItemView{
			UpdatedAt:     it.UpdatedAt,
			Code:          it.Code,
			Name:          it.Name,
			Description:   it.Description,
			ImageURL:      it.ImageURL,
			Tab:           it.Tab,
			Goods:         lines[i*3],
			Price:         lines[i*3+1],
			OriginalPrice: lines[i*3+2],
			Requirements:  progress,
			Eligible:      progress.Met,
			Limits:        limits,
			Stock:         it.Stock,
			EndsAt:        it.EndsAt,
		}
		views[i].MaxQuantity = resources.maxQuantity(it, &views[i], current != nil)
	}
	return views, nil
}

// queryBought 一次查出用户对设置了限购的商品在累计、at 当天和当前赛季已购买的份数
func queryBought(tx *gorm.DB, userID uint64, items []Item, at time.Time, current *season.Season) (map[stats.StatKey]int64, error) {
	keys := make([]stats.StatKey, 0, len(items))
	for i := range items {
		metric := Metric(items[i].Code)
		for _, lp := range limitPeriods(&items[i], at, current) {
			if lp.Period != "" {
				keys = append(keys, stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric})
			}
		}
	}
	return stats.GetBatch(tx, userID, keys)
}

// OrderView 玩家看到的订单, 价格和商品带名称
type OrderView struct {
	ID         uint64        `json:"id"`
	ItemCode   string        `json:"item_code"`
	Name       string        `json:"name"`
	Quantity   int64         `json:"quantity"`
	Price      []reward.Line `json:"price"` // 实际支付的总价
	Goods      []reward.Line `json:"goods"` // 实际得到的全部商品
	Status     string        `json:"status"`
	RefundedAt *time.Time    `json:"refunded_at"`
	CreatedAt  time.Time     `json:"created_at"`
}

// QueryUserOrders 分页获取用户的订单, 从新到旧
func QueryUserOrders(ctx context.Context, userID uint64, offset, limit int) (int64, []OrderView, error) {
	tx := db.DB(ctx)
	query := tx.Model(&Order{}).Where("user_id = ?", userID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}
	var orders []Order
	if err := query.Order("id DESC").Offset(offset).Limit(limit).Find(&orders).Error; err != nil {
		return 0, nil, err
	}
	views, err := newOrderViews(tx, orders)
	if err != nil {
		return 0, nil, err
	}
	return total, views, nil
}

// newOrderViews 订单带上价格和商品的名称
func newOrderViews(tx *gorm.DB, orders []Order) ([]OrderView, error) {
	bundles := make([]reward.Bundle, 0, len(orders)*2)
	for _, o := range orders {
		bundles = append(bundles, o.Price, o.Goods)
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	views := make([]OrderView, len(orders))
	for i, o := range orders {
		views[i] = OrderView{
			ID:         o.ID,
			ItemCode:   o.ItemCode,
			Name:       o.Name,
			Quantity:   o.Quantity,
			Price:      lines[i*2],
			Goods:      lines[i*2+1],
			Status:     o.Status,
			RefundedAt: o.RefundedAt,
			CreatedAt:  o.CreatedAt,
		}
	}
	return views, nil
}
