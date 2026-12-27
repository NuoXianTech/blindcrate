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

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// shopItemsCache 已启用商品静态定义的快照缓存, 仅用于列表浏览; 购买和退款始终直连数据库并叠加实时库存
var shopItemsCache = cache.New[[]Item](cache.NamespaceShopItems, cache.DefaultConfigTTL)

// loadEnabledShopItems 从缓存或数据库加载全部已启用商品定义
func loadEnabledShopItems(tx *gorm.DB) ([]Item, error) {
	return shopItemsCache.Get(db.TxContext(tx), func(loadCtx context.Context) ([]Item, error) {
		var items []Item
		if err := cache.LoaderDB(tx, loadCtx).Where("is_enabled").Order("sort_order, id").Find(&items).Error; err != nil {
			return nil, err
		}
		return items, nil
	})
}

// cloneShopItem 深拷贝商品中的引用字段与指针, 防止调用方修改缓存快照
func cloneShopItem(it Item) Item {
	it.Goods = it.Goods.Clone()
	it.Price = it.Price.Clone()
	it.OriginalPrice = it.OriginalPrice.Clone()
	it.Requirements = condition.Clone(it.Requirements)
	if it.Stock != nil {
		stock := *it.Stock
		it.Stock = &stock
	}
	if it.StartsAt != nil {
		t := *it.StartsAt
		it.StartsAt = &t
	}
	if it.EndsAt != nil {
		t := *it.EndsAt
		it.EndsAt = &t
	}
	return it
}

// overlayLiveStock 为设置了有限库存的商品从数据库回读实时剩余库存, 避免缓存展示旧库存
func overlayLiveStock(tx *gorm.DB, items []Item) error {
	var ids []uint64
	for i := range items {
		if items[i].Stock != nil {
			ids = append(ids, items[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	type stockRow struct {
		ID    uint64
		Stock *int64
	}
	var rows []stockRow
	if err := tx.Model(&Item{}).Select("id, stock").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	byID := make(map[uint64]*int64, len(rows))
	for _, row := range rows {
		byID[row.ID] = row.Stock
	}
	for i := range items {
		if items[i].Stock == nil {
			continue
		}
		if live, ok := byID[items[i].ID]; ok {
			items[i].Stock = live
		}
	}
	return nil
}
