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
	"slices"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// venuesSnapshot 地图静态配置快照, 含已软删除记录供进行中的对局与历史统计范围使用
type venuesSnapshot struct {
	enabled        []Venue
	byCode         map[string]Venue
	unscopedByCode map[string]Venue
}

// venuesCache 地图配置快照缓存, 缓存中剥离仅后台验算使用的 Simulation.Balance 减小内存占用
var venuesCache = cache.New[*venuesSnapshot](cache.NamespaceVenues, cache.DefaultConfigTTL)

// loadVenues 从缓存或数据库加载地图快照
func loadVenues(tx *gorm.DB) (*venuesSnapshot, error) {
	return venuesCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*venuesSnapshot, error) {
		var all []Venue
		if err := cache.LoaderDB(tx, loadCtx).Unscoped().Order("sort_order, id").Find(&all).Error; err != nil {
			return nil, err
		}
		snap := &venuesSnapshot{
			enabled:        make([]Venue, 0, len(all)),
			byCode:         make(map[string]Venue, len(all)),
			unscopedByCode: make(map[string]Venue, len(all)),
		}
		for _, v := range all {
			// 在线路径不消费 Balance 验算明细, 剥离大字段以降低常驻内存
			v.Simulation.Balance = nil
			snap.unscopedByCode[v.Code] = v
			if !v.DeletedAt.Valid {
				snap.byCode[v.Code] = v
				if v.IsEnabled {
					snap.enabled = append(snap.enabled, v)
				}
			}
		}
		return snap, nil
	})
}

// cloneVenue 深拷贝地图中的切片字段, 防止调用方修改缓存快照
func cloneVenue(v Venue) Venue {
	v.EntryCost = v.EntryCost.Clone()
	v.Requirements = condition.Clone(v.Requirements)
	if v.Lots.Tiers != nil {
		tiers := make([]Tier, len(v.Lots.Tiers))
		for i, t := range v.Lots.Tiers {
			t.Depot.Slots = slices.Clone(t.Depot.Slots)
			t.Depot.Swings = slices.Clone(t.Depot.Swings)
			tiers[i] = t
		}
		v.Lots.Tiers = tiers
	}
	v.Auction.QuickWin = slices.Clone(v.Auction.QuickWin)
	v.Bots.Pve = slices.Clone(v.Bots.Pve)
	v.Bots.Ranked = slices.Clone(v.Bots.Ranked)
	v.Consumables.Allowed = slices.Clone(v.Consumables.Allowed)
	v.Host.Personas = slices.Clone(v.Host.Personas)
	v.Simulation.Tiers = slices.Clone(v.Simulation.Tiers)
	return v
}

// CachedEnabled 返回全部已启用地图的副本, 按排序值和 ID 排列
func CachedEnabled(tx *gorm.DB) ([]Venue, error) {
	snap, err := loadVenues(tx)
	if err != nil {
		return nil, err
	}
	out := make([]Venue, len(snap.enabled))
	for i, v := range snap.enabled {
		out[i] = cloneVenue(v)
	}
	return out, nil
}

// CachedByCode 按代码获取地图副本; includeDeleted 为 true 时包含已软删除的地图
func CachedByCode(tx *gorm.DB, code string, includeDeleted bool) (*Venue, bool, error) {
	snap, err := loadVenues(tx)
	if err != nil {
		return nil, false, err
	}
	table := snap.byCode
	if includeDeleted {
		table = snap.unscopedByCode
	}
	v, ok := table[code]
	if !ok {
		return nil, false, nil
	}
	cloned := cloneVenue(v)
	return &cloned, true, nil
}
