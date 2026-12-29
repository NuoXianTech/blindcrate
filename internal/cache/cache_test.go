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
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

func TestStore_CacheHitBypassAndInvalidation(t *testing.T) {
	ns := "test_store_basic"
	s := New[int](ns, time.Minute)

	var loads atomic.Int32
	loader := func(context.Context) (int, error) {
		return int(loads.Add(1)), nil
	}

	// 首次加载命中 loader, 二次读取命中内存缓存
	v1, err := s.Get(context.Background(), loader)
	if err != nil || v1 != 1 {
		t.Fatalf("first Get = (%d, %v), want (1, nil)", v1, err)
	}
	v2, err := s.Get(context.Background(), loader)
	if err != nil || v2 != 1 || loads.Load() != 1 {
		t.Fatalf("second Get = (%d, %v) loads=%d, want (1, nil) loads=1", v2, err, loads.Load())
	}

	// Bypass 上下文直连 loader 且不污染缓存
	vBypass, err := s.Get(Bypass(context.Background()), loader)
	if err != nil || vBypass != 2 {
		t.Fatalf("bypass Get = (%d, %v), want (2, nil)", vBypass, err)
	}
	v3, err := s.Get(context.Background(), loader)
	if err != nil || v3 != 1 {
		t.Fatalf("Get after bypass = (%d, %v), want cached 1", v3, err)
	}

	// Invalidate 后重新加载
	Invalidate(context.Background(), ns)
	v4, err := s.Get(context.Background(), loader)
	if err != nil || v4 != 3 {
		t.Fatalf("Get after Invalidate = (%d, %v), want (3, nil)", v4, err)
	}
}

func TestStore_StaleFillPreventedByGeneration(t *testing.T) {
	ns := "test_store_stale_fill"
	s := New[string](ns, time.Minute)

	started := make(chan struct{})
	release := make(chan struct{})
	var done sync.WaitGroup
	done.Add(1)

	go func() {
		defer done.Done()
		_, _ = s.Get(context.Background(), func(context.Context) (string, error) {
			close(started)
			<-release
			return "stale-v1", nil
		})
	}()

	<-started

	// 加载进行中发生写变更并失效缓存
	Invalidate(context.Background(), ns)
	close(release)
	done.Wait()

	// 旧加载不应回填缓存, 下一次 Get 必须读取最新值
	got, err := s.Get(context.Background(), func(context.Context) (string, error) {
		return "fresh-v2", nil
	})
	if err != nil || got != "fresh-v2" {
		t.Fatalf("Get after concurrent invalidation = (%q, %v), want fresh-v2", got, err)
	}
}

func TestKeyedStore_SingleKeyAndPubSubInvalidation(t *testing.T) {
	ns := "test_keyed_users"
	parseUint := func(s string) (uint64, bool) {
		v, err := strconv.ParseUint(s, 10, 64)
		return v, err == nil
	}
	formatUint := func(id uint64) string {
		return strconv.FormatUint(id, 10)
	}
	s := NewKeyed[uint64, string](ns, time.Minute, 10, formatUint, parseUint)

	var loads atomic.Int32
	loadUser := func(id uint64) func(context.Context) (string, error) {
		return func(context.Context) (string, error) {
			n := loads.Add(1)
			return "u" + strconv.FormatUint(id, 10) + "-v" + strconv.FormatInt(int64(n), 10), nil
		}
	}

	u1, _ := s.Get(context.Background(), 1, loadUser(1))
	u2, _ := s.Get(context.Background(), 2, loadUser(2))
	if u1 != "u1-v1" || u2 != "u2-v2" {
		t.Fatalf("unexpected initial values: u1=%q u2=%q", u1, u2)
	}

	// 模拟来自其他实例的单键失效广播: 只清除 user 1, 不影响 user 2
	handlePubSubMessage(encodePubSubMessage("other-instance", []string{ns + ":1"}))

	u1After, _ := s.Get(context.Background(), 1, loadUser(1))
	u2After, _ := s.Get(context.Background(), 2, loadUser(2))
	if u1After != "u1-v3" {
		t.Fatalf("u1 after key invalidation = %q, want u1-v3", u1After)
	}
	if u2After != "u2-v2" {
		t.Fatalf("u2 should stay cached, got %q, want u2-v2", u2After)
	}

	// 本实例发出的回声消息应被忽略
	handlePubSubMessage(encodePubSubMessage(instanceID, []string{ns + ":2"}))
	u2Echo, _ := s.Get(context.Background(), 2, loadUser(2))
	if u2Echo != "u2-v2" {
		t.Fatalf("echo message should be ignored, got %q, want u2-v2", u2Echo)
	}

	// KeyedStore 也应支持 Bypass 上下文直连 loader 且不污染缓存
	u2Bypass, err := s.Get(Bypass(context.Background()), 2, loadUser(2))
	if err != nil || u2Bypass != "u2-v4" {
		t.Fatalf("bypass keyed Get = (%q, %v), want u2-v4", u2Bypass, err)
	}
	u2AfterBypass, _ := s.Get(context.Background(), 2, loadUser(2))
	if u2AfterBypass != "u2-v2" {
		t.Fatalf("u2 after bypass = %q, want cached u2-v2", u2AfterBypass)
	}
}

func TestLoaderDB_ChoosesConnection(t *testing.T) {
	tx := &gorm.DB{Statement: &gorm.Statement{Context: Bypass(context.Background())}}
	if got := LoaderDB(tx, context.Background()); got != tx {
		t.Fatalf("LoaderDB with Bypass should return caller tx")
	}

	plainTx := &gorm.DB{Statement: &gorm.Statement{Context: context.Background()}}
	ctx := t.Context()
	got := LoaderDB(plainTx, ctx)
	if db.Ready() {
		if got == plainTx || got.Statement.Context != ctx || got.ConnPool != db.DB(ctx).ConnPool {
			t.Fatal("LoaderDB should use the global connection pool when initialized")
		}
	} else if got != plainTx {
		t.Fatalf("LoaderDB with uninitialized global DB should fallback to caller tx")
	}
}
