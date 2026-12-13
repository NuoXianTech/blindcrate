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
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"gorm.io/gorm"
)

// newStubTx 构造不依赖真实数据库连接的 GORM DB 句柄, 仅用于测试上下文绑定与记忆逻辑
func newStubTx() *gorm.DB {
	tx := &gorm.DB{Config: &gorm.Config{}}
	tx.Statement = &gorm.Statement{DB: tx, Context: context.Background()}
	return tx
}

func TestCollectPrefetch(t *testing.T) {
	conditions := []Condition{
		{Type: TypeMinBalance, Params: json.RawMessage(`{"currency":"chip","amount":100}`)},
		{Type: TypeHasItem, Params: json.RawMessage(`{"item_id":42,"quantity":2}`)},
		{Type: TypeMinStat, Params: json.RawMessage(`{"scope":"mode:ranked","metric":"matches","count":5}`)},
		group(TypeAnyOf, `"count":1`,
			`{"type":"min_balance","params":{"currency":"gem","amount":10}}`,
			`{"type":"stat_limit","params":{"scope":"venue:dock","period":"day","metric":"wins","count":3}}`),
		group(TypeNoneOf, "",
			`{"type":"has_item","params":{"item_id":99,"quantity":1}}`),
		{Type: "unknown_type", Params: json.RawMessage(`{}`)},
		{Type: TypeMinBalance, Params: json.RawMessage(`{"currency":123}`)},
	}

	plan := &PrefetchPlan{}
	if err := collectPrefetch(nil, plan, conditions); err != nil {
		t.Fatalf("collectPrefetch failed: %v", err)
	}

	wantCurrencies := map[string]struct{}{"chip": {}, "gem": {}}
	if !reflect.DeepEqual(plan.currencies, wantCurrencies) {
		t.Errorf("currencies = %v, want %v", plan.currencies, wantCurrencies)
	}

	wantItems := map[uint64]struct{}{42: {}, 99: {}}
	if !reflect.DeepEqual(plan.itemIDs, wantItems) {
		t.Errorf("itemIDs = %v, want %v", plan.itemIDs, wantItems)
	}

	wantStats := map[statRef]struct{}{
		{scope: "mode:ranked", period: stats.PeriodTotal, metric: "matches"}: {},
		{scope: "venue:dock", period: stats.PeriodNameDay, metric: "wins"}:   {},
	}
	if !reflect.DeepEqual(plan.statRefs, wantStats) {
		t.Errorf("statRefs = %v, want %v", plan.statRefs, wantStats)
	}
}

func TestEvalContextMemoAndIsolation(t *testing.T) {
	type keyA struct{}
	type keyB struct{}

	baseNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ec := newEvalContext(101, baseNow)
	tx := attachEvalContext(newStubTx(), ec)

	if got := Now(tx); !got.Equal(baseNow) {
		t.Fatalf("Now(tx) = %v, want %v", got, baseNow)
	}
	if got := Now(nil); got.IsZero() {
		t.Fatalf("Now(nil) returned zero time")
	}

	callsA := 0
	for range 3 {
		v, err := Memo(tx, 101, keyA{}, func() (int64, error) {
			callsA++
			return 1500, nil
		})
		if err != nil || v != 1500 {
			t.Fatalf("Memo keyA = (%d, %v), want (1500, nil)", v, err)
		}
	}
	if callsA != 1 {
		t.Errorf("keyA loader called %d times, want 1", callsA)
	}

	// 不同 key 互不干扰
	vB, err := Memo(tx, 101, keyB{}, func() (string, error) { return "ok", nil })
	if err != nil || vB != "ok" {
		t.Fatalf("Memo keyB = (%q, %v), want (\"ok\", nil)", vB, err)
	}

	// 跨用户不共享记忆项
	callsOther := 0
	vOther, err := Memo(tx, 202, keyA{}, func() (int64, error) {
		callsOther++
		return 900, nil
	})
	if err != nil || vOther != 900 || callsOther != 1 {
		t.Fatalf("Memo other user = (%d, %v, calls=%d), want (900, nil, 1)", vOther, err, callsOther)
	}

	// 返回错误的结果不被缓存, 再次调用会重试
	type keyErr struct{}
	errCalls := 0
	wantErr := errors.New("boom")
	if _, err := Memo(tx, 101, keyErr{}, func() (int, error) {
		errCalls++
		return 0, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("first error Memo = %v, want %v", err, wantErr)
	}
	val, err := Memo(tx, 101, keyErr{}, func() (int, error) {
		errCalls++
		return 7, nil
	})
	if err != nil || val != 7 || errCalls != 2 {
		t.Fatalf("retry Memo = (%d, %v, calls=%d), want (7, nil, 2)", val, err, errCalls)
	}

	// nil tx 安全降级为直接执行 loader
	nilCalls := 0
	vNil, err := Memo(nil, 101, keyA{}, func() (int, error) {
		nilCalls++
		return 11, nil
	})
	if err != nil || vNil != 11 || nilCalls != 1 {
		t.Fatalf("Memo nil tx = (%d, %v, calls=%d), want (11, nil, 1)", vNil, err, nilCalls)
	}
}

func TestPrefetchedInventory(t *testing.T) {
	ec := newEvalContext(7, time.Now())
	ec.inventory = map[uint64]InventoryState{
		10: {Exists: true, Quantity: 3},
		11: {Exists: true, Quantity: 0},
		12: {Exists: false, Quantity: 0},
	}
	tx := attachEvalContext(newStubTx(), ec)

	state, ok := PrefetchedInventory(tx, 7, 10)
	if !ok || !state.Exists || state.Quantity != 3 {
		t.Errorf("item 10 = (%+v, %v), want ({Exists:true Quantity:3}, true)", state, ok)
	}
	state, ok = PrefetchedInventory(tx, 7, 11)
	if !ok || !state.Exists || state.Quantity != 0 {
		t.Errorf("item 11 = (%+v, %v), want ({Exists:true Quantity:0}, true)", state, ok)
	}
	state, ok = PrefetchedInventory(tx, 7, 12)
	if !ok || state.Exists || state.Quantity != 0 {
		t.Errorf("item 12 = (%+v, %v), want ({Exists:false Quantity:0}, true)", state, ok)
	}
	if _, ok := PrefetchedInventory(tx, 7, 999); ok {
		t.Errorf("unprefetched item 999 should return ok=false")
	}
	if _, ok := PrefetchedInventory(tx, 8, 10); ok {
		t.Errorf("cross-user lookup should return ok=false")
	}
	if _, ok := PrefetchedInventory(nil, 7, 10); ok {
		t.Errorf("nil tx lookup should return ok=false")
	}
}

func TestPrepareNoOpAndAutoPrepare(t *testing.T) {
	if got, err := Prepare(nil, 1, []Condition{{Type: TypeEmailVerified}}); err != nil || got != nil {
		t.Fatalf("Prepare(nil) = (%v, %v), want (nil, nil)", got, err)
	}

	tx := newStubTx()
	got, err := Prepare(tx, 1, nil, []Condition{})
	if err != nil || got != tx {
		t.Fatalf("Prepare with empty groups should return original tx without allocating context")
	}
	if evalContextFor(got, 1) != nil {
		t.Fatalf("empty Prepare should not attach EvalContext")
	}

	if needsAutoPrepare(nil) {
		t.Errorf("empty conditions should not need auto-prepare")
	}
	if needsAutoPrepare([]Condition{{Type: TypeEmailVerified}}) {
		t.Errorf("single non-group condition should not need auto-prepare")
	}
	if !needsAutoPrepare([]Condition{{Type: TypeEmailVerified}, {Type: TypeAccountAge}}) {
		t.Errorf("multiple conditions should need auto-prepare")
	}
	if !needsAutoPrepare([]Condition{group(TypeAnyOf, `"count":1`, openWindow)}) {
		t.Errorf("single group condition should need auto-prepare")
	}
}
