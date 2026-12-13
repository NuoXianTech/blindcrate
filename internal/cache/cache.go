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

package cache

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

// 缓存命名空间, 静态配置表的命名空间与 pack 的 section code 保持一致, 便于配置包导入后一次性按段失效
const (
	NamespaceSettings    = "settings"
	NamespaceCurrencies  = "currencies"
	NamespaceQualities   = "qualities"
	NamespaceItems       = "items"
	NamespaceSeasons     = "seasons"
	NamespaceRankedTiers = "ranked_tiers"
	NamespaceVenues      = "venues"
	NamespaceLootPools   = "loot_pools"
	NamespaceBotPersonas = "bot_personas"
	NamespaceBotNames    = "bot_names"
	NamespaceMissions    = "missions"
	NamespaceShopItems   = "shop_items"
	NamespaceCodexSets   = "codex_sets"
	NamespaceCheckinDays = "checkin_days"
	NamespaceAuthUsers   = "auth_users"
)

// DefaultConfigTTL 静态配置缓存的默认兜底过期时间, 即使 Redis Pub/Sub 瞬断也能自动恢复新鲜数据
const DefaultConfigTTL = 5 * time.Minute

type bypassContextKey struct{}

// safeContext 兜底 nil 上下文, 避免 context.WithoutCancel(nil) panic
func safeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Bypass 返回一个跳过进程内缓存读取的上下文, 用于配置包预览/导入及需要读事务内未提交数据的写事务
func Bypass(ctx context.Context) context.Context {
	return context.WithValue(safeContext(ctx), bypassContextKey{}, true)
}

// IsBypassed 当前上下文是否要求绕过进程内缓存直接查库
func IsBypassed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(bypassContextKey{}).(bool)
	return v
}

// LoaderDB 为缓存回源选择数据库连接: 处于 Bypass 上下文(或测试未初始化全局 Postgres)时沿用调用方事务 tx,
// 常规回源时使用脱离请求取消的独立连接 db.DB(loadCtx), 避免未提交写事务污染全局缓存或单请求取消拖累 singleflight
func LoaderDB(tx *gorm.DB, loadCtx context.Context) *gorm.DB {
	if tx != nil && (IsBypassed(db.TxContext(tx)) || !db.Ready()) {
		return tx
	}
	return db.DB(loadCtx)
}

type registryEntry struct {
	invalidateAll func()
	invalidateKey func(key string)
}

var (
	registryMu sync.RWMutex
	registry   = map[string][]registryEntry{}
)

func register(namespace string, entry registryEntry) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[namespace] = append(registry[namespace], entry)
}

// dispatchLocal 按 target 触发本地缓存失效; target 为 "namespace" 时清空整个命名空间, 为 "namespace:key" 时仅失效单个键
func dispatchLocal(target string) {
	namespace, key, hasKey := strings.Cut(target, ":")
	if namespace == "" {
		return
	}

	registryMu.RLock()
	entries := append([]registryEntry(nil), registry[namespace]...)
	registryMu.RUnlock()

	for _, e := range entries {
		if hasKey && e.invalidateKey != nil {
			e.invalidateKey(key)
		} else if e.invalidateAll != nil {
			e.invalidateAll()
		}
	}
}

// Store 面向整表静态配置快照的进程内缓存, 支持 TTL、singleflight 防击穿与版本号防旧值回填
type Store[T any] struct {
	namespace  string
	ttl        time.Duration
	mu         sync.RWMutex
	value      T
	loaded     bool
	expiresAt  time.Time
	generation uint64
	group      singleflight.Group
}

// New 创建一个命名空间下的整表快照缓存并注册到全局失效表
func New[T any](namespace string, ttl time.Duration) *Store[T] {
	if ttl <= 0 {
		ttl = DefaultConfigTTL
	}
	s := &Store[T]{
		namespace: namespace,
		ttl:       ttl,
	}
	register(namespace, registryEntry{
		invalidateAll: s.InvalidateLocal,
	})
	return s
}

// Get 获取缓存值, 未命中或已过期时通过 singleflight 合并并发加载; 上下文标记 Bypass 时直连 loader 且不回写缓存
func (s *Store[T]) Get(ctx context.Context, loader func(context.Context) (T, error)) (T, error) {
	if IsBypassed(ctx) {
		return loader(ctx)
	}

	now := time.Now()
	s.mu.RLock()
	if s.loaded && now.Before(s.expiresAt) {
		v := s.value
		s.mu.RUnlock()
		return v, nil
	}
	s.mu.RUnlock()

	val, err, _ := s.group.Do("load", func() (interface{}, error) {
		// 二次检查, 避免前一个 singleflight 刚回填完又重复查库
		now := time.Now()
		s.mu.RLock()
		if s.loaded && now.Before(s.expiresAt) {
			v := s.value
			s.mu.RUnlock()
			return v, nil
		}
		startGen := s.generation
		s.mu.RUnlock()

		loadCtx := context.WithoutCancel(safeContext(ctx))
		loadedVal, err := loader(loadCtx)
		if err != nil {
			return loadedVal, err
		}

		// 若加载期间发生过失效(generation 变化), 本次不回写缓存以免旧值覆盖新变更
		s.mu.Lock()
		if s.generation == startGen {
			s.value = loadedVal
			s.loaded = true
			s.expiresAt = time.Now().Add(s.ttl)
		}
		s.mu.Unlock()
		return loadedVal, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return val.(T), nil
}

// InvalidateLocal 清空当前进程内的快照并递增版本号, 阻止在途旧加载回填
func (s *Store[T]) InvalidateLocal() {
	s.mu.Lock()
	s.generation++
	s.loaded = false
	var zero T
	s.value = zero
	s.expiresAt = time.Time{}
	s.mu.Unlock()
}

type keyedItem[V any] struct {
	value     V
	expiresAt time.Time
}

// KeyedStore 面向按主键索引的轻量级进程内缓存(如鉴权用户缓存), 带容量上限、单键失效与版本号防旧值回填
type KeyedStore[K comparable, V any] struct {
	namespace  string
	ttl        time.Duration
	maxSize    int
	formatKey  func(K) string
	parseKey   func(string) (K, bool)
	mu         sync.RWMutex
	items      map[K]keyedItem[V]
	keyGens    map[K]uint64
	globalGen  uint64
	group      singleflight.Group
}

// NewKeyed 创建一个按键索引的有界进程内缓存并注册整表与单键失效回调
func NewKeyed[K comparable, V any](
	namespace string,
	ttl time.Duration,
	maxSize int,
	formatKey func(K) string,
	parseKey func(string) (K, bool),
) *KeyedStore[K, V] {
	if ttl <= 0 {
		ttl = DefaultConfigTTL
	}
	if maxSize <= 0 {
		maxSize = 10000
	}
	s := &KeyedStore[K, V]{
		namespace: namespace,
		ttl:       ttl,
		maxSize:   maxSize,
		formatKey: formatKey,
		parseKey:  parseKey,
		items:     make(map[K]keyedItem[V]),
		keyGens:   make(map[K]uint64),
	}
	register(namespace, registryEntry{
		invalidateAll: s.InvalidateLocal,
		invalidateKey: func(raw string) {
			if parseKey == nil {
				s.InvalidateLocal()
				return
			}
			if k, ok := parseKey(raw); ok {
				s.DeleteLocal(k)
			}
		},
	})
	return s
}

// Get 获取指定键的缓存值, 未命中时按 key 做 singleflight 合并加载
func (s *KeyedStore[K, V]) Get(ctx context.Context, key K, loader func(context.Context) (V, error)) (V, error) {
	if IsBypassed(ctx) {
		return loader(ctx)
	}

	now := time.Now()
	s.mu.RLock()
	if item, ok := s.items[key]; ok && now.Before(item.expiresAt) {
		s.mu.RUnlock()
		return item.value, nil
	}
	s.mu.RUnlock()

	sfKey := s.singleflightKey(key)
	val, err, _ := s.group.Do(sfKey, func() (interface{}, error) {
		now := time.Now()
		s.mu.RLock()
		if item, ok := s.items[key]; ok && now.Before(item.expiresAt) {
			s.mu.RUnlock()
			return item.value, nil
		}
		startGlobalGen := s.globalGen
		startKeyGen := s.keyGens[key]
		s.mu.RUnlock()

		loadCtx := context.WithoutCancel(safeContext(ctx))
		loadedVal, err := loader(loadCtx)
		if err != nil {
			return loadedVal, err
		}

		s.mu.Lock()
		if s.globalGen == startGlobalGen && s.keyGens[key] == startKeyGen {
			if len(s.items) >= s.maxSize {
				s.evictLocked(time.Now())
			}
			s.items[key] = keyedItem[V]{
				value:     loadedVal,
				expiresAt: time.Now().Add(s.ttl),
			}
		}
		s.mu.Unlock()
		return loadedVal, nil
	})
	if err != nil {
		var zero V
		return zero, err
	}
	return val.(V), nil
}

// DeleteLocal 仅失效本地单个键并递增该键版本号
func (s *KeyedStore[K, V]) DeleteLocal(key K) {
	s.mu.Lock()
	s.keyGens[key]++
	delete(s.items, key)
	// 限制 keyGens 映射长期累积, 超过容量上限两倍时随全局版本号重置
	if len(s.keyGens) > s.maxSize*2 {
		s.globalGen++
		s.keyGens = make(map[K]uint64)
	}
	s.mu.Unlock()
}

// InvalidateLocal 清空该命名空间下全部本地缓存键
func (s *KeyedStore[K, V]) InvalidateLocal() {
	s.mu.Lock()
	s.globalGen++
	s.items = make(map[K]keyedItem[V])
	s.keyGens = make(map[K]uint64)
	s.mu.Unlock()
}

func (s *KeyedStore[K, V]) singleflightKey(key K) string {
	if s.formatKey != nil {
		return s.formatKey(key)
	}
	return fmt.Sprint(key)
}

// evictLocked 在写锁下优先清理已过期项, 若仍达上限则随机驱逐约 1/8 的条目以控制内存上界
func (s *KeyedStore[K, V]) evictLocked(now time.Time) {
	for k, item := range s.items {
		if !now.Before(item.expiresAt) {
			delete(s.items, k)
		}
	}
	if len(s.items) < s.maxSize {
		return
	}
	target := len(s.items) / 8
	if target < 1 {
		target = 1
	}
	removed := 0
	for k := range s.items {
		delete(s.items, k)
		removed++
		if removed >= target {
			break
		}
	}
}
