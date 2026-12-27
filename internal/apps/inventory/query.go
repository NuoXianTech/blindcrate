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

package inventory

import (
	"context"
	"fmt"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

// usableEffects 可以在背包中直接使用的效果代码, 只在启动前写入
var usableEffects = map[string]bool{}

// MarkUsable 登记一种可以在背包中直接使用的效果, 由 effect 模块在注册背包场景的效果时调用, 需要在启动前调用
func MarkUsable(effectCode string) {
	usableEffects[effectCode] = true
}

// UserItemDetail 背包中的一种物品, 附带物品信息
type UserItemDetail struct {
	ItemID        uint64    `json:"item_id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Quality       int16     `json:"quality"`
	Category      string    `json:"category"` // 类别代码, 见 item.RegisterCategory
	ImageURL      string    `json:"image_url"`
	SellCurrency  string    `json:"sell_currency"`
	SellPrice     int64     `json:"sell_price"`
	Width         int16     `json:"width"`
	Height        int16     `json:"height"`
	Effect        string    `json:"effect"` // 使用效果代码, 空表示不能使用, 见 effect 模块; 已删除的物品为空
	Usable        bool      `json:"usable"` // 可以在背包中直接使用, 见 MarkUsable
	IsEnabled     bool      `json:"is_enabled"`
	IsPlaceholder bool      `json:"is_placeholder"` // 物品已被删除, 按占位物品展示
	Quantity      int64     `json:"quantity"`
	CreatedAt     time.Time `json:"created_at"` // 首次获得时间
	UpdatedAt     time.Time `json:"updated_at"`
}

// QueryUserItems 获取用户背包中数量大于 0 的物品, 按品质从高到低排序
//
// 已删除的物品按占位物品返回; 占位物品没有品质, 排在最后, 按品质筛选时不会出现。
func QueryUserItems(ctx context.Context, userID uint64, req *ListItemsRequest) (int64, []UserItemDetail, error) {
	offset := (req.Current - 1) * req.Size

	quality := fmt.Sprintf("COALESCE(items.quality, %d)", item.PlaceholderQuality)
	query := db.DB(ctx).Model(&UserItem{}).
		Joins("LEFT JOIN items ON items.id = inventory_items.item_id AND items.deleted_at IS NULL").
		Where("inventory_items.user_id = ? AND inventory_items.quantity > 0", userID)
	if len(req.ItemIDs) > 0 {
		query = query.Where("inventory_items.item_id IN ?", req.ItemIDs)
	}
	if req.Quality != nil {
		query = query.Where(quality+" = ?", *req.Quality)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	var rows []UserItem
	if err := query.Select("inventory_items.*").
		Order(quality + " DESC, inventory_items.item_id").Offset(offset).Limit(req.Size).
		Find(&rows).Error; err != nil {
		return 0, nil, err
	}
	ids := make([]uint64, len(rows))
	for i := range rows {
		ids[i] = rows[i].ItemID
	}
	items, err := item.Resolve(db.DB(ctx), ids)
	if err != nil {
		return 0, nil, err
	}

	details := make([]UserItemDetail, len(rows))
	for i, row := range rows {
		target := items[row.ItemID]
		details[i] = UserItemDetail{
			ItemID:        row.ItemID,
			Name:          target.Name,
			Description:   target.Description,
			Quality:       target.Quality,
			Category:      target.Category,
			ImageURL:      target.ImageURL,
			SellCurrency:  target.SellCurrency,
			SellPrice:     target.SellPrice,
			Width:         target.Width,
			Height:        target.Height,
			Effect:        target.Effect,
			Usable:        usableEffects[target.Effect],
			IsEnabled:     target.IsEnabled,
			IsPlaceholder: target.IsPlaceholder,
			Quantity:      row.Quantity,
			CreatedAt:     row.CreatedAt,
			UpdatedAt:     row.UpdatedAt,
		}
	}
	return total, details, nil
}
