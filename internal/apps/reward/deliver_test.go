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

package reward

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
)

func TestFailureOf(t *testing.T) {
	_, tooLarge := Bundle{Currencies: []CurrencyLine{{Currency: "chip", Amount: wallet.MaxAmount}, {Currency: "chip", Amount: 1}}}.Normalize()
	cases := []struct {
		name string
		err  error
		want Failure
	}{
		{"no error", nil, Delivered},
		{"nothing to deliver", errNothing, Unavailable},
		{"wrapped nothing to deliver", fmt.Errorf("grant user 1: %w", errNothing), Unavailable},
		{"item deleted", errors.New(item.ItemNotFound), Unavailable},
		{"item delisted", errors.New(item.ItemDisabled), Unavailable},
		{"currency missing", errors.New(wallet.CurrencyNotFound), Unavailable},
		{"currency disabled", errors.New(wallet.CurrencyDisabled), Unavailable},
		{"amount over the limit", errors.New(wallet.AmountInvalid), TooLarge},
		{"quantity over the limit", errors.New(inventory.QuantityInvalid), TooLarge},
		{"normalize over the limit", tooLarge, TooLarge},
		{"insufficient balance", errors.New(wallet.InsufficientBalance), Delivered},
		{"insufficient quantity", errors.New(inventory.InsufficientQuantity), Delivered},
		{"idempotency conflict", errors.New(IdempotencyConflict), Delivered},
		{"other", errors.New("connection reset"), Delivered},
	}
	for _, c := range cases {
		if got := FailureOf(c.err); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestMapFailure(t *testing.T) {
	unavailable := errors.New("reward unavailable")
	tooLarge := errors.New("reward too large")
	dbErr := errors.New("db timeout")

	if got := MapFailure(nil, unavailable, tooLarge); got != nil {
		t.Errorf("nil: got %v, want nil", got)
	}
	if got := MapFailure(errors.New(item.ItemNotFound), unavailable, tooLarge); got != unavailable {
		t.Errorf("unavailable: got %v, want %v", got, unavailable)
	}
	if got := MapFailure(errors.New(wallet.AmountInvalid), unavailable, tooLarge); got != tooLarge {
		t.Errorf("tooLarge: got %v, want %v", got, tooLarge)
	}
	if got := MapFailure(dbErr, unavailable, tooLarge); got != dbErr {
		t.Errorf("other: got %v, want %v", got, dbErr)
	}
	if got := Delivered.Map(unavailable, tooLarge); got != nil {
		t.Errorf("Delivered.Map: got %v, want nil", got)
	}
}

func TestMergeLines(t *testing.T) {
	if got := MergeLines(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty: got %#v, want non-nil empty slice", got)
	}

	input := []Line{
		{Currency: "chip", Name: "筹码", Amount: 100},
		{ItemID: 10, Name: "钥匙", Amount: 2},
		{Currency: "gem", Name: "宝石", Amount: 5},
		{Currency: "chip", Name: "筹码", Amount: 250},
		{ItemID: 10, Name: "钥匙", Amount: 3},
		{ItemID: 20, Name: "宝箱", Amount: 1},
	}
	want := []Line{
		{Currency: "chip", Name: "筹码", Amount: 350},
		{Currency: "gem", Name: "宝石", Amount: 5},
		{ItemID: 10, Name: "钥匙", Amount: 5},
		{ItemID: 20, Name: "宝箱", Amount: 1},
	}
	if got := MergeLines(input); !reflect.DeepEqual(got, want) {
		t.Errorf("MergeLines:\n got %+v\nwant %+v", got, want)
	}

	// 超过 int64 上限时保留为独立行, 后续同类项继续合入新行
	overflow := []Line{
		{Currency: "chip", Name: "筹码", Amount: math.MaxInt64 - 10},
		{Currency: "chip", Name: "筹码", Amount: 20},
		{Currency: "chip", Name: "筹码", Amount: 30},
	}
	wantOverflow := []Line{
		{Currency: "chip", Name: "筹码", Amount: math.MaxInt64 - 10},
		{Currency: "chip", Name: "筹码", Amount: 50},
	}
	if got := MergeLines(overflow); !reflect.DeepEqual(got, wantOverflow) {
		t.Errorf("MergeLines overflow:\n got %+v\nwant %+v", got, wantOverflow)
	}
}

func TestPrepareWith(t *testing.T) {
	items := map[uint64]*item.Item{
		1: {ID: 1, IsEnabled: true, SellCurrency: "chip", SellPrice: 50},
		2: {ID: 2, IsEnabled: false, SellCurrency: "chip", SellPrice: 80},
		3: {ID: 3, IsEnabled: false, SellCurrency: "chip", SellPrice: 0},
	}

	// 下架物品按回收价折算并与原有货币合并, 上架物品原样保留
	got, err := prepareWith(Bundle{
		Currencies: []CurrencyLine{{Currency: "chip", Amount: 100}},
		Items:      []ItemLine{{ItemID: 1, Quantity: 2}, {ItemID: 2, Quantity: 3}},
	}, items)
	if err != nil {
		t.Fatalf("prepareWith valid: %v", err)
	}
	want := Bundle{
		Currencies: []CurrencyLine{{Currency: "chip", Amount: 340}},
		Items:      []ItemLine{{ItemID: 1, Quantity: 2}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("prepareWith valid:\n got %+v\nwant %+v", got, want)
	}

	// 全部为无回收价的下架物品时返回 Unavailable
	_, err = prepareWith(Bundle{Items: []ItemLine{{ItemID: 3, Quantity: 1}}}, items)
	if FailureOf(err) != Unavailable {
		t.Errorf("nothing to deliver: got err %v (failure %d), want Unavailable", err, FailureOf(err))
	}

	// 合并后超出单笔上限时返回 TooLarge
	_, err = prepareWith(Bundle{
		Currencies: []CurrencyLine{{Currency: "chip", Amount: wallet.MaxAmount}},
		Items:      []ItemLine{{ItemID: 2, Quantity: 1}},
	}, items)
	if FailureOf(err) != TooLarge {
		t.Errorf("too large: got err %v (failure %d), want TooLarge", err, FailureOf(err))
	}
}

func TestReceivedLinesEmpty(t *testing.T) {
	got, err := ReceivedLines(nil, nil)
	if err != nil {
		t.Fatalf("ReceivedLines empty: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("ReceivedLines empty: got %#v, want non-nil empty slice", got)
	}
}

func TestDeliverBatchEmptyAndRecordFailure(t *testing.T) {
	batch, err := DeliverBatch(nil, 1, "sp", nil)
	if err != nil {
		t.Fatalf("empty DeliverBatch: %v", err)
	}
	if len(batch.Claimed) != 0 || batch.Skipped != 0 || batch.FirstFailure != Delivered {
		t.Fatalf("unexpected empty batch: %+v", batch)
	}
	if got, err := batch.Received(nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty Received: got %#v, %v", got, err)
	}

	if batch.recordFailure(errors.New("db down")) {
		t.Errorf("non-content error should not be recorded as failure")
	}
	if !batch.recordFailure(errors.New(wallet.AmountInvalid)) {
		t.Errorf("too large should be recorded")
	}
	if !batch.recordFailure(errors.New(item.ItemDisabled)) {
		t.Errorf("unavailable should be recorded")
	}
	if batch.Skipped != 2 || batch.FirstFailure != TooLarge {
		t.Errorf("batch = %+v, want Skipped=2 FirstFailure=TooLarge", batch)
	}
}
