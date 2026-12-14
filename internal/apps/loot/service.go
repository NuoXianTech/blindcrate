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

package loot

import (
	"context"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// lootSnapshot 掉落池与原始条目快照, 物品/货币详情在读取时与各自缓存动态拼装以保证联动一致
type lootSnapshot struct {
	poolsByCode map[string]Pool
	entries     map[uint64][]Entry
}

// lootCache 掉落池与条目整表快照缓存
var lootCache = cache.New[*lootSnapshot](cache.NamespaceLootPools, cache.DefaultConfigTTL)

// loadLoot 从缓存或数据库加载全部掉落池及条目快照
func loadLoot(tx *gorm.DB) (*lootSnapshot, error) {
	return lootCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*lootSnapshot, error) {
		q := cache.LoaderDB(tx, loadCtx)
		var pools []Pool
		if err := q.Find(&pools).Error; err != nil {
			return nil, err
		}
		var entries []Entry
		if err := q.Order("id").Find(&entries).Error; err != nil {
			return nil, err
		}
		snap := &lootSnapshot{
			poolsByCode: make(map[string]Pool, len(pools)),
			entries:     make(map[uint64][]Entry, len(pools)),
		}
		for _, pool := range pools {
			snap.poolsByCode[pool.Code] = pool
		}
		for _, entry := range entries {
			snap.entries[entry.PoolID] = append(snap.entries[entry.PoolID], entry)
		}
		return snap, nil
	})
}

func init() {
	audit.RegisterAction(ActionLootPoolCreate, "新建掉落池")
	audit.RegisterAction(ActionLootPoolUpdate, "修改掉落池")
	audit.RegisterAction(ActionLootPoolDelete, "删除掉落池")
	audit.RegisterAction(ActionLootPoolEntriesUpdate, "修改掉落池条目")
	params.RegisterSource(SourcePool, params.Source{Options: poolOptions})
	wallet.RegisterCurrencyColumn("loot_pool_entries", "currency")
}

// poolOptions 可以选的掉落池, 按代码排列; 已停用的也可以选, 启用后生效
func poolOptions(tx *gorm.DB) ([]params.Option, error) {
	var pools []Pool
	if err := tx.Order("code").Find(&pools).Error; err != nil {
		return nil, err
	}
	options := make([]params.Option, len(pools))
	for i, pool := range pools {
		options[i] = params.Option{Value: pool.Code, Label: pool.Name, Hint: pool.Code}
		if !pool.IsEnabled {
			options[i].Hint += " 已停用"
		}
	}
	return options, nil
}

// EntryDetail 掉落池条目, 附带物品或货币信息和当前的概率
type EntryDetail struct {
	Entry
	Name        string  `json:"name"`         // 物品或货币的名称, 已删除的物品为占位名称
	Quality     int16   `json:"quality"`      // 物品品质, 货币为 0
	ImageURL    string  `json:"image_url"`    // 物品图片, 货币为空
	IsAvailable bool    `json:"is_available"` // 物品已上架或货币已启用, 否则不参与抽取
	Probability float64 `json:"probability"`  // 当前每次抽中的概率, 不参与抽取时为 0
}

// QueryEntries 获取掉落池的全部条目并计算概率, 按条目 ID 排序
//
// 已下架或删除的物品、已停用或不存在的货币不参与抽取, 概率按其余条目的权重计算, 与 Roll 一致。
func QueryEntries(tx *gorm.DB, poolID uint64) ([]EntryDetail, error) {
	snap, err := loadLoot(tx)
	if err != nil {
		return nil, err
	}
	return resolveEntries(tx, snap.entries[poolID])
}

// resolveEntries 将掉落池原始条目与物品、货币快照拼装为带可用状态和概率的详情列表
func resolveEntries(tx *gorm.DB, entries []Entry) ([]EntryDetail, error) {
	var itemIDs []uint64
	hasCurrency := false
	for _, entry := range entries {
		if entry.ItemID != 0 {
			itemIDs = append(itemIDs, entry.ItemID)
		} else {
			hasCurrency = true
		}
	}
	items, err := item.Resolve(tx, itemIDs)
	if err != nil {
		return nil, err
	}
	var currencies map[string]wallet.Currency
	if hasCurrency {
		if currencies, err = wallet.CachedCurrencyMap(tx); err != nil {
			return nil, err
		}
	}

	details := make([]EntryDetail, len(entries))
	var totalWeight int64
	for i, entry := range entries {
		detail := EntryDetail{Entry: entry}
		if entry.ItemID != 0 {
			target := items[entry.ItemID]
			detail.Name = target.Name
			detail.Quality = target.Quality
			detail.ImageURL = target.ImageURL
			detail.IsAvailable = target.IsEnabled && !target.IsPlaceholder
		} else if currency, ok := currencies[entry.Currency]; ok {
			detail.Name = currency.Name
			detail.IsAvailable = currency.IsEnabled
		} else {
			detail.Name = entry.Currency
		}
		if detail.IsAvailable {
			totalWeight += int64(entry.Weight)
		}
		details[i] = detail
	}
	for i := range details {
		if details[i].IsAvailable {
			details[i].Probability = float64(details[i].Weight) / float64(totalWeight)
		}
	}
	return details, nil
}

// QueryAvailable 按代码获取已启用的掉落池和其中可抽取的条目, 概率与 Roll 一致
//
// 需要多次抽取时(如货仓生成)先读出条目再在内存中抽取, 避免每次抽取都查库。
func QueryAvailable(tx *gorm.DB, code string) (*Pool, []EntryDetail, error) {
	snap, err := loadLoot(tx)
	if err != nil {
		return nil, nil, err
	}
	pool, ok := snap.poolsByCode[code]
	if !ok {
		return nil, nil, fault.NotFound(PoolNotFound)
	}
	if !pool.IsEnabled {
		return nil, nil, fault.NotFound(PoolDisabled)
	}

	entries, err := resolveEntries(tx, snap.entries[pool.ID])
	if err != nil {
		return nil, nil, err
	}
	available := make([]EntryDetail, 0, len(entries))
	for _, entry := range entries {
		if entry.IsAvailable {
			available = append(available, entry)
		}
	}
	if len(available) == 0 {
		return nil, nil, fault.NotFound(PoolEmpty)
	}
	return &pool, available, nil
}

// Drop 一次抽取的结果
type Drop struct {
	EntryID  uint64 `json:"entry_id"`
	ItemID   uint64 `json:"item_id,omitempty"`  // 掉落的物品, 与 Currency 二选一
	Currency string `json:"currency,omitempty"` // 掉落的货币
	Quantity int64  `json:"quantity"`           // 物品数量或货币金额
}

// Bundle 这一项掉落的内容
func (d Drop) Bundle() reward.Bundle {
	if d.ItemID != 0 {
		return reward.Bundle{Items: []reward.ItemLine{{ItemID: d.ItemID, Quantity: d.Quantity}}}
	}
	return reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: d.Currency, Amount: d.Quantity}}}
}

// Draw 从可抽取的条目中按权重抽取一项, 数量在条目的范围内均匀随机; entries 不能为空, 见 QueryAvailable
func Draw(entries []EntryDetail) Drop {
	return drawWith(entries, entryWeights(entries), RandInt64N)
}

// entryWeights 提取条目的权重数组, 供多次连续抽取复用
func entryWeights(entries []EntryDetail) []int64 {
	weights := make([]int64, len(entries))
	for i := range entries {
		weights[i] = int64(entries[i].Weight)
	}
	return weights
}

// drawWith 使用预提取的权重和指定的随机源从条目中抽取一项
func drawWith(entries []EntryDetail, weights []int64, randN func(int64) int64) Drop {
	entry := entries[PickIndexWith(weights, randN)]
	quantity := entry.MinQuantity + randN(entry.MaxQuantity-entry.MinQuantity+1)
	return Drop{EntryID: entry.ID, ItemID: entry.ItemID, Currency: entry.Currency, Quantity: quantity}
}

// RollResult 从掉落池中抽取的结果
type RollResult struct {
	PoolID uint64        `json:"pool_id"`
	Drops  []Drop        `json:"drops"`  // 按抽取顺序
	Bundle reward.Bundle `json:"bundle"` // 合并后的掉落, 交给 reward.Apply 发放
}

// Roll 从已启用的掉落池中按权重独立抽取 times 次, 只抽取不发放
//
// 抽取范围和概率与 QueryEntries 一致; 抽取时不加锁, 发放前物品被下架时 reward.Apply 返回 item.ItemDisabled。
// 抽取结果不会自动保存, 需要可追溯的玩法应把结果和发放写在同一个事务里。
// 同一物品或货币的掉落合计超过单笔变动上限时返回 inventory.QuantityInvalid 或 wallet.AmountInvalid, 配置条目时需考虑 times。
func Roll(tx *gorm.DB, code string, times int) (*RollResult, error) {
	if times < 1 || times > MaxRollTimes {
		return nil, fault.Invalid(RollTimesInvalid)
	}
	pool, entries, err := QueryAvailable(tx, code)
	if err != nil {
		return nil, err
	}

	weights := entryWeights(entries)
	randN := NewCryptoRand().Int64N
	result := &RollResult{PoolID: pool.ID, Drops: make([]Drop, times)}
	var bundle reward.Bundle
	for i := range times {
		result.Drops[i] = drawWith(entries, weights, randN)
		bundle.Add(result.Drops[i].Bundle())
	}
	if result.Bundle, err = bundle.Normalize(); err != nil {
		return nil, err
	}
	return result, nil
}

// PoolOdds 掉落池的公示概率
type PoolOdds struct {
	Code        string        `json:"code"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Entries     []EntryDetail `json:"entries"` // 只含可抽取的条目
}

// QueryOdds 获取已启用的掉落池中可抽取的条目和概率, 用于向玩家公示
func QueryOdds(ctx context.Context, code string) (*PoolOdds, error) {
	pool, entries, err := QueryAvailable(db.DB(ctx), code)
	if err != nil {
		return nil, err
	}
	return &PoolOdds{Code: pool.Code, Name: pool.Name, Description: pool.Description, Entries: entries}, nil
}
