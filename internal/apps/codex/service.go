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

package codex

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// codexSetsSnapshot 已启用图鉴收集组的静态配置快照
type codexSetsSnapshot struct {
	enabled []Set
	byCode  map[string]Set
}

// codexSetsCache 已启用图鉴收集组的整表快照缓存
var codexSetsCache = cache.New[*codexSetsSnapshot](cache.NamespaceCodexSets, cache.DefaultConfigTTL)

// loadEnabledSets 从缓存或数据库加载全部已启用的图鉴收集组
func loadEnabledSets(tx *gorm.DB) (*codexSetsSnapshot, error) {
	return codexSetsCache.Get(db.TxContext(tx), func(loadCtx context.Context) (*codexSetsSnapshot, error) {
		var list []Set
		if err := cache.LoaderDB(tx, loadCtx).Where("is_enabled").Order("sort_order, id").Find(&list).Error; err != nil {
			return nil, err
		}
		snap := &codexSetsSnapshot{
			enabled: list,
			byCode:  make(map[string]Set, len(list)),
		}
		for _, s := range list {
			snap.byCode[s.Code] = s
		}
		return snap, nil
	})
}

// cloneSet 深拷贝收集组中的引用字段, 防止调用方修改缓存快照
func cloneSet(s Set) Set {
	s.ItemIDs = slices.Clone(s.ItemIDs)
	s.Reward = s.Reward.Clone()
	return s
}

// cachedEnabledSets 返回全部已启用收集组的深拷贝列表
func cachedEnabledSets(tx *gorm.DB) ([]Set, error) {
	snap, err := loadEnabledSets(tx)
	if err != nil {
		return nil, err
	}
	out := make([]Set, len(snap.enabled))
	for i, s := range snap.enabled {
		out[i] = cloneSet(s)
	}
	return out, nil
}

// cachedEnabledSetByCode 按代码获取已启用收集组的深拷贝
func cachedEnabledSetByCode(tx *gorm.DB, code string) (Set, bool, error) {
	snap, err := loadEnabledSets(tx)
	if err != nil {
		return Set{}, false, err
	}
	s, ok := snap.byCode[code]
	if !ok {
		return Set{}, false, nil
	}
	return cloneSet(s), true, nil
}

func init() {
	reward.RegisterBizType(BizReward, "图鉴奖励")
	reward.RegisterBundleUsage("codex_sets", "reward")
	audit.RegisterAction(ActionCreate, "新建收集组")
	audit.RegisterAction(ActionUpdate, "修改收集组")
	audit.RegisterAction(ActionDelete, "删除收集组")
}

// codePattern 收集组代码, 小写字母、数字和下划线
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// maxMissingShown 物品不合法时提示中最多列出的物品 ID 数
const maxMissingShown = 10

// Validate 保存收集组前校验配置, 校验后物品去重并从小到大排列, 奖励合并同类项
//
// 配置不合法时返回 fault.KindInvalid 错误; 其他错误为查库失败等内部错误。名称等文本字段需要调用方先去掉首尾空白。
// 新加入的物品需为未删除的藏品, 可以是已下架的: 下架期间不计入进度, 重新上架后再计入。
// kept 为修改前已在组内的物品, 其中之后被删除或不再是藏品的可以保留, 同样不计入进度, 启停和修改其他字段时不必先移除。
func Validate(tx *gorm.DB, s *Set, kept []uint64) error {
	if !codePattern.MatchString(s.Code) {
		return fault.Invalid(CodeInvalid)
	}
	if n := utf8.RuneCountInString(s.Name); n < 1 || n > maxNameLength {
		return fault.Invalid(NameInvalid)
	}
	if utf8.RuneCountInString(s.Description) > maxDescriptionLength {
		return fault.Invalid(DescriptionInvalid)
	}
	ids := slices.Clone(s.ItemIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return fault.Invalid(ItemsEmpty)
	}
	if len(ids) > MaxSetItems {
		return fault.Invalid(ItemsTooMany)
	}
	var found []uint64
	if err := tx.Model(&item.Item{}).Where("id IN ? AND category = ?", ids, item.CategoryCollectible).Pluck("id", &found).Error; err != nil {
		return err
	}
	if len(found) != len(ids) {
		var missing []string
		for _, id := range ids {
			if !slices.Contains(found, id) && !slices.Contains(kept, id) && len(missing) < maxMissingShown {
				missing = append(missing, strconv.FormatUint(id, 10))
			}
		}
		if len(missing) > 0 {
			return fault.Invalid(ItemsInvalid, strings.Join(missing, ", "))
		}
	}
	s.ItemIDs = ids
	bundle, err := reward.Check(tx, s.Reward)
	if err != nil {
		var invalid *reward.InvalidError
		if errors.As(err, &invalid) {
			return fault.Invalid(RewardInvalid, invalid.Reason)
		}
		return err
	}
	if bundle.IsEmpty() {
		return fault.Invalid(RewardEmpty)
	}
	s.Reward = bundle
	return nil
}

// EntryView 图鉴中的一种藏品, 没有收集时只返回品质和图片
type EntryView struct {
	ItemID       uint64     `json:"item_id"`
	Name         string     `json:"name"`        // 收集后才返回
	Description  string     `json:"description"` // 收集后才返回
	Quality      int16      `json:"quality"`
	ImageURL     string     `json:"image_url"`     // 没有收集时也返回, 由前端显示为剪影
	SellCurrency string     `json:"sell_currency"` // 收集后才返回
	SellPrice    int64      `json:"sell_price"`    // 物品当前的卖出单价, 收集后才返回; 0 表示不可出售
	Collected    bool       `json:"collected"`
	FirstAt      *time.Time `json:"first_at"` // 第一次获得的时间, 没有收集时为空
	Quantity     int64      `json:"quantity"` // 背包中现有的数量, 卖出或用掉后为 0
}

// SetView 玩家看到的收集组, 带收集进度和领取情况
type SetView struct {
	Code        string        `json:"code"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	ItemIDs     []uint64      `json:"item_ids"`  // 组内启用的藏品, 按图鉴中的顺序排列
	Collected   int           `json:"collected"` // 其中已收集的数量
	Reward      []reward.Line `json:"reward"`
	Claimed     bool          `json:"claimed"`
	Claimable   bool          `json:"claimable"` // 已集齐且未领取
}

// CodexData 玩家的图鉴
type CodexData struct {
	Items     []EntryView `json:"items"`     // 全部启用的藏品, 按品质从高到低、ID 排列
	Collected int         `json:"collected"` // 已收集的藏品数
	Sets      []SetView   `json:"sets"`      // 启用的收集组, 按排序值和 ID 排列; 组内没有启用的藏品时不返回
	Claimable int         `json:"claimable"` // 可以领取的收集组数
}

// entryRow 一种启用的藏品和用户的背包行, 没有收集时背包的字段为空
type entryRow struct {
	ID           uint64
	Name         string
	Description  string
	Quality      int16
	ImageURL     string
	SellCurrency string
	SellPrice    int64
	FirstAt      *time.Time
	Quantity     int64
}

// newEntry 图鉴中的一格, 没有收集时去掉名称、说明和售价
func newEntry(row entryRow) EntryView {
	entry := EntryView{
		ItemID:    row.ID,
		Quality:   row.Quality,
		ImageURL:  row.ImageURL,
		Collected: row.FirstAt != nil,
		FirstAt:   row.FirstAt,
		Quantity:  row.Quantity,
	}
	if entry.Collected {
		entry.Name = row.Name
		entry.Description = row.Description
		entry.SellCurrency = row.SellCurrency
		entry.SellPrice = row.SellPrice
	}
	return entry
}

// QueryCodex 获取用户的图鉴: 全部启用的藏品和收集情况, 以及启用的收集组的进度
func QueryCodex(ctx context.Context, userID uint64) (*CodexData, error) {
	tx := db.DB(ctx)
	var rows []entryRow
	if err := tx.Model(&item.Item{}).
		Select("items.id, items.name, items.description, items.quality, items.image_url, items.sell_currency, items.sell_price, "+
			"inventory_items.created_at AS first_at, COALESCE(inventory_items.quantity, 0) AS quantity").
		Joins("LEFT JOIN inventory_items ON inventory_items.item_id = items.id AND inventory_items.user_id = ?", userID).
		Where("items.category = ? AND items.is_enabled", item.CategoryCollectible).
		Order("items.quality DESC, items.id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	data := &CodexData{Items: make([]EntryView, len(rows)), Sets: []SetView{}}
	for i, row := range rows {
		data.Items[i] = newEntry(row)
		if data.Items[i].Collected {
			data.Collected++
		}
	}

	sets, err := cachedEnabledSets(tx)
	if err != nil {
		return nil, err
	}
	if len(sets) == 0 {
		return data, nil
	}
	claimed, err := queryClaimed(tx, userID, sets)
	if err != nil {
		return nil, err
	}
	bundles := make([]reward.Bundle, len(sets))
	for i := range sets {
		bundles[i] = sets[i].Reward
	}
	lines, err := reward.Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	for i := range sets {
		s := &sets[i]
		ids, collected := members(data.Items, s.ItemIDs)
		if len(ids) == 0 {
			continue
		}
		view := SetView{
			Code:        s.Code,
			Name:        s.Name,
			Description: s.Description,
			ItemIDs:     ids,
			Collected:   collected,
			Reward:      lines[i],
			Claimed:     claimed[s.ID],
		}
		view.Claimable = !view.Claimed && collected == len(ids)
		if view.Claimable {
			data.Claimable++
		}
		data.Sets = append(data.Sets, view)
	}
	return data, nil
}

// members 收集组中启用的藏品和其中已收集的数量, 按 entries 的顺序排列; entries 为全部启用的藏品
func members(entries []EntryView, itemIDs []uint64) ([]uint64, int) {
	in := make(map[uint64]bool, len(itemIDs))
	for _, id := range itemIDs {
		in[id] = true
	}
	ids := []uint64{}
	collected := 0
	for _, entry := range entries {
		if in[entry.ItemID] {
			ids = append(ids, entry.ItemID)
			if entry.Collected {
				collected++
			}
		}
	}
	return ids, collected
}

// queryClaimed 一次查出用户领取过哪些收集组
func queryClaimed(tx *gorm.DB, userID uint64, sets []Set) (map[uint64]bool, error) {
	ids := make([]uint64, len(sets))
	for i := range sets {
		ids[i] = sets[i].ID
	}
	var rows []uint64
	if err := tx.Model(&ClaimRecord{}).Where("set_id IN ? AND user_id = ?", ids, userID).Pluck("set_id", &rows).Error; err != nil {
		return nil, err
	}
	claimed := make(map[uint64]bool, len(rows))
	for _, id := range rows {
		claimed[id] = true
	}
	return claimed, nil
}

// failureError 将奖励内容本身不可发放的原因转换为图鉴模块错误, 非内容失败返回 nil
func failureError(failure reward.Failure) error {
	switch failure {
	case reward.Unavailable:
		return fault.Forbidden(RewardUnavailable)
	case reward.TooLarge:
		return fault.Forbidden(RewardTooLarge)
	default:
		return nil
	}
}

// ClaimResult 领取的结果
type ClaimResult struct {
	Received []reward.Line `json:"received"` // 实际得到的货币和物品, 已下架的物品按回收价折成了货币
}

// Claim 领取收集组的奖励, 需要集齐组内全部启用的藏品
//
// 领取记录的主键防止重复领取, 发放的幂等键再兜底一次; 不对配置表加共享锁, 避免并发领取触发 MultiXact 争用。
// 奖励中已下架或已删除的物品按回收价折成货币; 货币已停用时返回 RewardUnavailable, 可以之后再领取。
func Claim(ctx context.Context, userID uint64, code string) (*ClaimResult, error) {
	var delivery *reward.Delivery
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		s, ok, err := cachedEnabledSetByCode(tx, code)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound(SetNotFound)
		}
		ids, err := enabledMembers(tx, s.ItemIDs)
		if err != nil {
			return err
		}

		// 组内没有启用的藏品时玩家看不到这个收集组
		if len(ids) == 0 {
			return fault.NotFound(SetNotFound)
		}
		inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ClaimRecord{SetID: s.ID, UserID: userID})
		if inserted.Error != nil {
			return inserted.Error
		}
		if inserted.RowsAffected == 0 {
			return fault.Conflict(AlreadyClaimed)
		}
		var collected int64
		if err := tx.Model(&inventory.UserItem{}).Where("user_id = ? AND item_id IN ?", userID, ids).Count(&collected).Error; err != nil {
			return err
		}
		if collected < int64(len(ids)) {
			return fault.Conflict(NotCompleted)
		}

		// 奖励发不出时不记领取, 奖励改好后还可以领
		delivery, err = reward.Deliver(tx, &reward.ApplyRequest{
			UserID:         userID,
			Bundle:         s.Reward,
			BizType:        BizReward,
			BizID:          strconv.FormatUint(s.ID, 10),
			IdempotencyKey: fmt.Sprintf("codex:%d:%d", s.ID, userID),
			Remark:         s.Name,
		})
		if failure := failureError(reward.FailureOf(err)); failure != nil {
			return failure
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	delivery.Push(ctx)
	received, err := delivery.Received(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	return &ClaimResult{Received: received}, nil
}

// ClaimAllResult 一键领取的结果
type ClaimAllResult struct {
	ClaimedCount int           `json:"claimed_count"` // 本次成功领取的收集组数
	Received     []reward.Line `json:"received"`      // 合并后的实际获得货币和物品
}

// ClaimAll 一键领取当前所有已集齐且未领取的收集组奖励
//
// 单个收集组奖励暂时无法发放时通过及时释放的保存点跳过该组继续领取其余收集组; 若全部可领收集组都无法发放则返回对应错误。
func ClaimAll(ctx context.Context, userID uint64) (*ClaimAllResult, error) {
	var batch *reward.BatchDelivery
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		sets, err := cachedEnabledSets(tx)
		if err != nil {
			return err
		}
		if len(sets) == 0 {
			return fault.Conflict(NoClaimableSet)
		}
		claimed, err := queryClaimed(tx, userID, sets)
		if err != nil {
			return err
		}

		unclaimed := make([]Set, 0, len(sets))
		var allItemIDs []uint64
		for _, s := range sets {
			if claimed[s.ID] || len(s.ItemIDs) == 0 {
				continue
			}
			unclaimed = append(unclaimed, s)
			allItemIDs = append(allItemIDs, s.ItemIDs...)
		}
		if len(unclaimed) == 0 {
			return fault.Conflict(NoClaimableSet)
		}

		resolved, err := item.Resolve(tx, allItemIDs)
		if err != nil {
			return err
		}

		type setCandidate struct {
			set       Set
			memberIDs []uint64
		}
		candidates := make([]setCandidate, 0, len(unclaimed))
		needIDs := make(map[uint64]struct{})
		for _, s := range unclaimed {
			memberIDs := make([]uint64, 0, len(s.ItemIDs))
			for _, id := range s.ItemIDs {
				if it := resolved[id]; it != nil && !it.IsPlaceholder && it.Category == item.CategoryCollectible && it.IsEnabled {
					memberIDs = append(memberIDs, id)
					needIDs[id] = struct{}{}
				}
			}
			if len(memberIDs) > 0 {
				candidates = append(candidates, setCandidate{set: s, memberIDs: memberIDs})
			}
		}
		if len(candidates) == 0 {
			return fault.Conflict(NoClaimableSet)
		}

		queryIDs := make([]uint64, 0, len(needIDs))
		for id := range needIDs {
			queryIDs = append(queryIDs, id)
		}
		var ownedRows []uint64
		if err := tx.Model(&inventory.UserItem{}).
			Where("user_id = ? AND item_id IN ?", userID, queryIDs).
			Pluck("item_id", &ownedRows).Error; err != nil {
			return err
		}
		owned := make(map[uint64]struct{}, len(ownedRows))
		for _, id := range ownedRows {
			owned[id] = struct{}{}
		}

		items := make([]reward.BatchItem, 0, len(candidates))
		for _, c := range candidates {
			completed := true
			for _, id := range c.memberIDs {
				if _, ok := owned[id]; !ok {
					completed = false
					break
				}
			}
			if !completed {
				continue
			}
			s := c.set
			items = append(items, reward.BatchItem{
				Request: reward.ApplyRequest{
					Bundle:         s.Reward,
					BizType:        BizReward,
					BizID:          strconv.FormatUint(s.ID, 10),
					IdempotencyKey: fmt.Sprintf("codex:%d:%d", s.ID, userID),
					Remark:         s.Name,
				},
				BeforeDeliver: func(tx *gorm.DB) error {
					inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ClaimRecord{
						SetID:  s.ID,
						UserID: userID,
					})
					if inserted.Error != nil {
						return inserted.Error
					}
					if inserted.RowsAffected == 0 {
						return reward.ErrSkipItem
					}
					return nil
				},
			})
		}
		if len(items) == 0 {
			return fault.Conflict(NoClaimableSet)
		}

		batch, err = reward.DeliverBatch(tx, userID, claimAllSavePoint, items)
		if err != nil {
			return err
		}
		if len(batch.Claimed) == 0 {
			if failure := failureError(batch.FirstFailure); failure != nil {
				return failure
			}
			return fault.Conflict(NoClaimableSet)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	batch.Push(ctx)
	received, err := batch.Received(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	return &ClaimAllResult{
		ClaimedCount: len(batch.Claimed),
		Received:     received,
	}, nil
}
