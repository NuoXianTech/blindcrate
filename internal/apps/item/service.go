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

package item

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() {
	audit.RegisterAction(ActionItemCreate, "新建物品")
	audit.RegisterAction(ActionItemUpdate, "修改物品")
	audit.RegisterAction(ActionItemDelete, "删除物品")
	audit.RegisterAction(ActionQualityCreate, "新建品质")
	audit.RegisterAction(ActionQualityUpdate, "修改品质")
	audit.RegisterAction(ActionQualityDelete, "删除品质")
	resource.Register(&resource.Default, SourceItem, resource.Source[resource.ID]{KeyColumn: "id", Namespace: cache.NamespaceItems, List: ItemOptions})
	resource.Register(&resource.Default, SourceQuality, resource.Source[resource.Code]{Namespace: cache.NamespaceQualities, List: qualityOptions})
	upload.RegisterPurpose(ImagePurpose, true, false, 512)
	upload.RegisterReference("items", "image_url")
	upload.RegisterReference("qualities", "reveal_url")
	wallet.RegisterCurrencyColumn("items", "sell_currency")
}

// ItemOptions 将调用方限定范围内的物品转换为统一选项。
func ItemOptions(tx *gorm.DB) ([]resource.Option[resource.ID], error) {
	var items []Item
	if err := tx.Select("id", "name", "quality", "is_enabled").Order("quality DESC, id").Find(&items).Error; err != nil {
		return nil, err
	}
	options := make([]resource.Option[resource.ID], len(items))
	for i, it := range items {
		options[i] = resource.Option[resource.ID]{
			Value:    resource.ID(it.ID),
			Label:    it.Name,
			Hint:     "#" + strconv.FormatUint(it.ID, 10),
			Quality:  it.Quality,
			Disabled: !it.IsEnabled,
		}
	}
	return options, nil
}

// qualityOptions 可以选的品质, 按等级从低到高
func qualityOptions(tx *gorm.DB) ([]resource.Choice, error) {
	var qualities []Quality
	if err := tx.Order("level").Find(&qualities).Error; err != nil {
		return nil, err
	}
	options := make([]resource.Choice, len(qualities))
	for i, q := range qualities {
		options[i] = resource.Choice{Value: resource.Code(strconv.Itoa(int(q.Level))), Label: q.Name, Quality: q.Level}
	}
	return options, nil
}

// Placeholder 生成占位物品, 保留原物品 ID, 按 currency 回收
func Placeholder(id uint64, currency string) *Item {
	return &Item{
		ID:            id,
		Name:          placeholderName(id),
		Quality:       PlaceholderQuality,
		Category:      CategoryCollectible,
		SellCurrency:  currency,
		SellPrice:     PlaceholderSellPrice,
		Width:         1,
		Height:        1,
		IsPlaceholder: true,
	}
}

// placeholderName 占位物品名称, 带上原物品 ID, 删了多个物品时玩家能区分
func placeholderName(id uint64) string {
	return fmt.Sprintf("未知物品 #%d", id)
}

type itemsSnapshot struct {
	byID map[uint64]Item
}

type qualitiesSnapshot struct {
	list          []Quality
	scanDurations map[int16]int32
}

var (
	itemsCache     = cache.New[*itemsSnapshot](cache.NamespaceItems, cache.DefaultConfigTTL)
	qualitiesCache = cache.New[*qualitiesSnapshot](cache.NamespaceQualities, cache.DefaultConfigTTL)
)

func cloneItem(it Item) *Item {
	it.EffectParams = maps.Clone(it.EffectParams)
	return &it
}

func loadItemsSnapshot(tx *gorm.DB) (*itemsSnapshot, error) {
	return itemsCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*itemsSnapshot, error) {
		var rows []Item
		if err := cache.LoaderDB(tx, loadCtx).Find(&rows).Error; err != nil {
			return nil, err
		}
		byID := make(map[uint64]Item, len(rows))
		for _, it := range rows {
			byID[it.ID] = it
		}
		return &itemsSnapshot{byID: byID}, nil
	})
}

func loadQualitiesSnapshot(tx *gorm.DB) (*qualitiesSnapshot, error) {
	return qualitiesCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*qualitiesSnapshot, error) {
		rows := []Quality{}
		if err := cache.LoaderDB(tx, loadCtx).Order("sort_order, level").Find(&rows).Error; err != nil {
			return nil, err
		}
		durations := make(map[int16]int32, len(rows))
		for _, quality := range rows {
			durations[quality.Level] = quality.ScanMs
		}
		return &qualitiesSnapshot{list: rows, scanDurations: durations}, nil
	})
}

// CachedByID 按 ID 从进程内缓存获取未删除物品副本, 事务绕过上下文下自动回退查库
func CachedByID(tx *gorm.DB, id uint64) (*Item, bool, error) {
	snap, err := loadItemsSnapshot(tx)
	if err != nil {
		return nil, false, err
	}
	it, ok := snap.byID[id]
	if !ok {
		return nil, false, nil
	}
	return cloneItem(it), true, nil
}

// Resolve 按 ID 批量获取物品, 已删除或不存在的物品返回占位物品, 占位物品按基础货币回收; 没有选择基础货币时占位物品不能出售
//
// 背包展示、卖出、货仓暗拍等读取用户持有的物品时都应走这里, 占位规则只在这一处决定。
func Resolve(tx *gorm.DB, ids []uint64) (map[uint64]*Item, error) {
	result := make(map[uint64]*Item, len(ids))
	if len(ids) == 0 {
		return result, nil
	}

	ctx := db.TxContext(tx)
	if cache.IsBypassed(ctx) {
		var items []Item
		if err := tx.Where("id IN ?", ids).Find(&items).Error; err != nil {
			return nil, err
		}
		for i := range items {
			result[items[i].ID] = &items[i]
		}
	} else {
		snap, err := loadItemsSnapshot(tx)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if _, seen := result[id]; seen {
				continue
			}
			if it, ok := snap.byID[id]; ok {
				result[id] = cloneItem(it)
			}
		}
	}

	var currency string
	for _, id := range ids {
		if result[id] != nil {
			continue
		}
		if currency == "" {
			economy, err := settings.Economy.Get(ctx)
			if err != nil {
				return nil, err
			}
			currency = economy.BaseCurrency
		}
		result[id] = Placeholder(id, currency)
	}
	return result, nil
}

var (
	// codePattern 品质和类别的代码, 小写字母、数字和下划线
	codePattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
	// qualityColorPattern 品质颜色, 统一为小写的 #rrggbb
	qualityColorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

	// categories 已注册的物品类别, 按注册顺序, 只在启动前写入
	categories = []Category{
		{Code: CategoryCollectible, Label: "藏品"},
	}
)

// RegisterCategory 注册一个物品类别, 如道具、门票, 需要在启动前调用; 代码格式不正确或重复时 panic
func RegisterCategory(code, label string) {
	if !codePattern.MatchString(code) {
		panic(fmt.Sprintf("item: invalid category %q", code))
	}
	if FindCategory(code) != nil {
		panic(fmt.Sprintf("item: category %s already registered", code))
	}
	categories = append(categories, Category{Code: code, Label: label})
}

// Categories 全部物品类别, 按注册顺序
func Categories() []Category {
	return slices.Clone(categories)
}

// FindCategory 按代码查找物品类别, 没有注册时返回 nil
func FindCategory(code string) *Category {
	for i := range categories {
		if categories[i].Code == code {
			return &categories[i]
		}
	}
	return nil
}

// QueryQualities 获取全部品质, 按排序值和等级排列
func QueryQualities(ctx context.Context) ([]Quality, error) {
	snap, err := loadQualitiesSnapshot(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	return slices.Clone(snap.list), nil
}

// ValidateQuality 校验品质的代码、名称、颜色和特效
func ValidateQuality(q *Quality) error {
	if !codePattern.MatchString(q.Code) {
		return fault.Invalid(QualityCodeInvalid)
	}
	if n := utf8.RuneCountInString(q.Name); n < 1 || n > 32 {
		return fault.Invalid(QualityNameInvalid)
	}
	if !qualityColorPattern.MatchString(q.Color) {
		return fault.Invalid(QualityColorInvalid)
	}
	if q.Effect != "" && q.Effect != QualityEffectRainbow {
		return fault.Invalid(QualityEffectInvalid)
	}
	return nil
}

// CheckQuality 品质等级必须存在, 不存在时返回 QualityNotFound
//
// 对品质加共享锁, 防止保存物品时品质被并发删除。
func CheckQuality(tx *gorm.DB, level int16) error {
	var q Quality
	if err := q.Exact(tx.Clauses(clause.Locking{Strength: "SHARE"}), level); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fault.Invalid(QualityNotFound)
		}
		return err
	}
	return nil
}

// ScanDurations 每个品质等级的扫描时长, 毫秒
func ScanDurations(tx *gorm.DB) (map[int16]int32, error) {
	snap, err := loadQualitiesSnapshot(tx)
	if err != nil {
		return nil, err
	}
	return maps.Clone(snap.scanDurations), nil
}
