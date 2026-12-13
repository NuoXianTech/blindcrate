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

package condition

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

type evalContextKey struct{}

// InventoryState 用户背包中某件物品的预取状态: Exists 表示曾获得过该物品(含数量已消耗为 0 的记录)
type InventoryState struct {
	Exists   bool
	Quantity int64
}

type periodKeyEntry struct {
	key string
	ok  bool
}

type statRef struct {
	scope  string
	period string
	metric string
}

// PrefetchPlan 批量求值前由各条件类型收集的资源预取清单
type PrefetchPlan struct {
	currencies map[string]struct{}
	itemIDs    map[uint64]struct{}
	statRefs   map[statRef]struct{}
}

// AddCurrency 登记需要预取可用余额的货币代码
func (p *PrefetchPlan) AddCurrency(code string) {
	if code == "" {
		return
	}
	if p.currencies == nil {
		p.currencies = map[string]struct{}{}
	}
	p.currencies[code] = struct{}{}
}

// AddItem 登记需要预取背包记录与数量的物品 ID
func (p *PrefetchPlan) AddItem(ids ...uint64) {
	if len(ids) == 0 {
		return
	}
	if p.itemIDs == nil {
		p.itemIDs = map[uint64]struct{}{}
	}
	for _, id := range ids {
		if id != 0 {
			p.itemIDs[id] = struct{}{}
		}
	}
}

// AddStat 登记需要预取的用户统计引用(period 为配置中的周期名称, 空串按累计处理)
func (p *PrefetchPlan) AddStat(scope, period, metric string) {
	if scope == "" || metric == "" {
		return
	}
	if p.statRefs == nil {
		p.statRefs = map[statRef]struct{}{}
	}
	p.statRefs[statRef{scope: scope, period: periodOf(period), metric: metric}] = struct{}{}
}

// EvalContext 单次请求、单个用户作用域下的条件求值上下文, 承载批量预取快照与外部检查器结果记忆
type EvalContext struct {
	userID     uint64
	now        time.Time
	balances   map[string]int64
	inventory  map[uint64]InventoryState
	stats      map[stats.StatKey]int64
	periodKeys map[string]periodKeyEntry
	scopeNames map[string]string
	user       *auth.User
	userLoaded bool
	memo       map[any]any
}

func newEvalContext(userID uint64, now time.Time) *EvalContext {
	return &EvalContext{
		userID:     userID,
		now:        now,
		periodKeys: map[string]periodKeyEntry{},
		scopeNames: map[string]string{},
		memo:       map[any]any{},
	}
}

// RegisterPrefetcher 为已注册的条件类型补充批量预取收集器, 需在启动前调用
func RegisterPrefetcher[P any](conditionType string, fn func(tx *gorm.DB, plan *PrefetchPlan, decoded *P) error) {
	def, ok := definitions[conditionType]
	if !ok {
		panic(fmt.Sprintf("condition: prefetcher for unregistered type %s", conditionType))
	}
	def.prefetch = func(tx *gorm.DB, plan *PrefetchPlan, decoded any) error {
		return fn(tx, plan, decoded.(*P))
	}
}

// Prepare 扫描多组条件树并按资源类型最多各执行一次批量 SQL 预取, 返回携带 EvalContext 的 tx 副本
//
// 列表接口(任务、商城、地图等)在循环调用 Evaluate 或 FirstUnmet 前调用一次, 可将条件求值从 N+1 降为 O(1) 往返。
func Prepare(tx *gorm.DB, userID uint64, groups ...[]Condition) (*gorm.DB, error) {
	if tx == nil {
		return nil, nil
	}
	hasAny := false
	for _, conditions := range groups {
		if len(conditions) > 0 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return tx, nil
	}
	ec := newEvalContext(userID, time.Now())
	plan := &PrefetchPlan{}
	for _, conditions := range groups {
		if err := collectPrefetch(tx, plan, conditions); err != nil {
			return nil, err
		}
	}

	if len(plan.currencies) > 0 {
		codes := slices.Collect(maps.Keys(plan.currencies))
		var rows []wallet.Balance
		if err := tx.Select("currency, balance").
			Where("user_id = ? AND currency IN ?", userID, codes).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		ec.balances = make(map[string]int64, len(codes))
		for _, code := range codes {
			ec.balances[code] = 0
		}
		for _, row := range rows {
			ec.balances[row.Currency] = row.Balance
		}
	}

	if len(plan.itemIDs) > 0 {
		ids := slices.Collect(maps.Keys(plan.itemIDs))
		var rows []inventory.UserItem
		if err := tx.Select("item_id, quantity").
			Where("user_id = ? AND item_id IN ?", userID, ids).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		ec.inventory = make(map[uint64]InventoryState, len(ids))
		for _, id := range ids {
			ec.inventory[id] = InventoryState{}
		}
		for _, row := range rows {
			ec.inventory[row.ItemID] = InventoryState{Exists: true, Quantity: row.Quantity}
		}
	}

	if len(plan.statRefs) > 0 {
		keys := make([]stats.StatKey, 0, len(plan.statRefs))
		for ref := range plan.statRefs {
			periodKey, ok, err := ec.periodKey(tx, ref.period)
			if err != nil {
				return nil, err
			}
			if !ok || periodKey == "" {
				continue
			}
			keys = append(keys, stats.StatKey{Scope: ref.scope, Period: periodKey, Metric: ref.metric})
		}
		ec.stats = make(map[stats.StatKey]int64, len(keys))
		if len(keys) > 0 {
			fetched, err := stats.GetBatch(tx, userID, keys)
			if err != nil {
				return nil, err
			}
			for _, k := range keys {
				ec.stats[k] = fetched[k]
			}
		}
	}

	return attachEvalContext(tx, ec), nil
}

// collectPrefetch 递归收集一组条件(含嵌套条件组)涉及的预取资源, 忽略非法/未知条件留待求值阶段报错
func collectPrefetch(tx *gorm.DB, plan *PrefetchPlan, conditions []Condition) error {
	for i := range conditions {
		def, ok := definitions[conditions[i].Type]
		if !ok || def.prefetch == nil {
			continue
		}
		decoded, err := def.schema.Decode(conditions[i].Params, false)
		if err != nil {
			continue
		}
		if err := def.prefetch(tx, plan, decoded); err != nil {
			return err
		}
	}
	return nil
}

func attachEvalContext(tx *gorm.DB, ec *EvalContext) *gorm.DB {
	ctx := context.WithValue(db.TxContext(tx), evalContextKey{}, ec)
	return tx.WithContext(ctx)
}

// evalContextFor 返回 tx 上绑定且属于 userID 的求值上下文, 跨用户或不存时返回 nil
func evalContextFor(tx *gorm.DB, userID uint64) *EvalContext {
	if tx == nil || tx.Statement == nil || tx.Statement.Context == nil {
		return nil
	}
	ec, _ := tx.Statement.Context.Value(evalContextKey{}).(*EvalContext)
	if ec == nil || ec.userID != userID {
		return nil
	}
	return ec
}

// Now 返回当前求值上下文统一的基准时间, 无上下文时回退到 time.Now()
func Now(tx *gorm.DB) time.Time {
	if tx != nil && tx.Statement != nil && tx.Statement.Context != nil {
		if ec, ok := tx.Statement.Context.Value(evalContextKey{}).(*EvalContext); ok && ec != nil && !ec.now.IsZero() {
			return ec.now
		}
	}
	return time.Now()
}

// Memo 在当前请求/用户的 EvalContext 内记忆外部检查器的计算结果(如段位分、挂机禁赛、活跃对局、图鉴收集总数)
//
// 无 EvalContext 时直接执行 loader; key 应使用各模块私有的结构体类型以避免冲突。
func Memo[T any](tx *gorm.DB, userID uint64, key any, loader func() (T, error)) (T, error) {
	ec := evalContextFor(tx, userID)
	if ec == nil {
		return loader()
	}
	if cached, ok := ec.memo[key]; ok {
		return cached.(T), nil
	}
	val, err := loader()
	if err != nil {
		return val, err
	}
	ec.memo[key] = val
	return val, nil
}

// PrefetchedInventory 查询指定物品是否已在 EvalContext 中预取背包状态, 供图鉴等外部条件检查器复用
func PrefetchedInventory(tx *gorm.DB, userID, itemID uint64) (InventoryState, bool) {
	ec := evalContextFor(tx, userID)
	if ec == nil || ec.inventory == nil {
		return InventoryState{}, false
	}
	state, ok := ec.inventory[itemID]
	return state, ok
}

func (ec *EvalContext) balance(tx *gorm.DB, userID uint64, currency string) (int64, error) {
	if ec != nil && ec.balances != nil {
		if val, ok := ec.balances[currency]; ok {
			return val, nil
		}
	}
	var bal wallet.Balance
	if err := tx.Where("user_id = ? AND currency = ?", userID, currency).Limit(1).Find(&bal).Error; err != nil {
		return 0, err
	}
	if ec != nil {
		if ec.balances == nil {
			ec.balances = map[string]int64{}
		}
		ec.balances[currency] = bal.Balance
	}
	return bal.Balance, nil
}

func (ec *EvalContext) inventoryState(tx *gorm.DB, userID, itemID uint64) (InventoryState, error) {
	if ec != nil && ec.inventory != nil {
		if state, ok := ec.inventory[itemID]; ok {
			return state, nil
		}
	}
	var rows []inventory.UserItem
	if err := tx.Select("quantity").Where("user_id = ? AND item_id = ?", userID, itemID).Limit(1).Find(&rows).Error; err != nil {
		return InventoryState{}, err
	}
	state := InventoryState{}
	if len(rows) > 0 {
		state = InventoryState{Exists: true, Quantity: rows[0].Quantity}
	}
	if ec != nil {
		if ec.inventory == nil {
			ec.inventory = map[uint64]InventoryState{}
		}
		ec.inventory[itemID] = state
	}
	return state, nil
}

func (ec *EvalContext) periodKey(tx *gorm.DB, periodName string) (string, bool, error) {
	if ec != nil {
		if entry, ok := ec.periodKeys[periodName]; ok {
			return entry.key, entry.ok, nil
		}
	}
	at := Now(tx)
	if ec != nil && !ec.now.IsZero() {
		at = ec.now
	}
	key, ok, err := stats.PeriodKey(tx, periodName, at)
	if err != nil {
		return "", false, err
	}
	if ec != nil {
		ec.periodKeys[periodName] = periodKeyEntry{key: key, ok: ok}
	}
	return key, ok, nil
}

func (ec *EvalContext) statValue(tx *gorm.DB, userID uint64, scope, periodKey, metric string) (int64, error) {
	k := stats.StatKey{Scope: scope, Period: periodKey, Metric: metric}
	if ec != nil && ec.stats != nil {
		if val, ok := ec.stats[k]; ok {
			return val, nil
		}
	}
	val, err := stats.Get(tx, userID, scope, periodKey, metric)
	if err != nil {
		return 0, err
	}
	if ec != nil {
		if ec.stats == nil {
			ec.stats = map[stats.StatKey]int64{}
		}
		ec.stats[k] = val
	}
	return val, nil
}

func (ec *EvalContext) scopeName(tx *gorm.DB, scope string) (string, error) {
	if ec != nil {
		if name, ok := ec.scopeNames[scope]; ok {
			return name, nil
		}
	}
	name, err := ScopeName(tx, scope)
	if err != nil {
		return "", err
	}
	if ec != nil {
		ec.scopeNames[scope] = name
	}
	return name, nil
}

func (ec *EvalContext) loadUser(tx *gorm.DB, userID uint64) (*auth.User, error) {
	if ec != nil && ec.userLoaded {
		return ec.user, nil
	}
	user, err := auth.CachedUser(tx, userID)
	if err != nil {
		return nil, err
	}
	if ec != nil {
		ec.user = user
		ec.userLoaded = true
	}
	return user, nil
}
