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
	"reflect"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
)

func TestClassifyPurchaseConflict(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	int64Ptr := func(v int64) *int64 { return &v }
	timePtr := func(v time.Time) *time.Time { return &v }

	cases := []struct {
		name     string
		current  *Item
		quantity int64
		want     string
	}{
		{
			name:     "nil item",
			current:  nil,
			quantity: 1,
			want:     ItemNotFound,
		},
		{
			name:     "deleted item",
			current:  &Item{},
			quantity: 1,
			want:     ItemNotFound,
		},
		{
			name:     "disabled item",
			current:  &Item{ID: 1, IsEnabled: false},
			quantity: 1,
			want:     OffShelf,
		},
		{
			name:     "ended item",
			current:  &Item{ID: 1, IsEnabled: true, EndsAt: timePtr(now)},
			quantity: 1,
			want:     OffShelf,
		},
		{
			name:     "sold out",
			current:  &Item{ID: 1, IsEnabled: true, Stock: int64Ptr(2)},
			quantity: 3,
			want:     SoldOut,
		},
		{
			name:     "config updated concurrently with finite stock",
			current:  &Item{ID: 1, IsEnabled: true, Stock: int64Ptr(5)},
			quantity: 3,
			want:     PriceChanged,
		},
		{
			name:     "config updated concurrently with unlimited stock",
			current:  &Item{ID: 1, IsEnabled: true, Stock: nil},
			quantity: 3,
			want:     PriceChanged,
		},
	}

	for _, c := range cases {
		err := classifyPurchaseConflict(c.current, c.quantity, now)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

func TestScale(t *testing.T) {
	b := reward.Bundle{
		Currencies: []reward.CurrencyLine{{Currency: "chip", Amount: 50}},
		Items:      []reward.ItemLine{{ItemID: 7, Quantity: 2}},
	}
	want := reward.Bundle{
		Currencies: []reward.CurrencyLine{{Currency: "chip", Amount: 150}},
		Items:      []reward.ItemLine{{ItemID: 7, Quantity: 6}},
	}
	if got := scale(b, 3); !reflect.DeepEqual(got, want) {
		t.Errorf("scale:\n got %+v\nwant %+v", got, want)
	}
}

func TestRefundMailContent(t *testing.T) {
	order := &Order{ID: 42, Name: "金宝箱", Quantity: 2}
	if got, want := refundMailContent(order, "筹码 1,200"), "你在商城购买的「金宝箱」×2(订单 #42)已由管理员办理退款, 退还 筹码 1,200, 对应商品已收回。"; got != want {
		t.Errorf("paid refund: got %q, want %q", got, want)
	}
	if got, want := refundMailContent(order, ""), "你在商城购买的「金宝箱」×2(订单 #42)已由管理员办理退款, 对应商品已收回。"; got != want {
		t.Errorf("free refund: got %q, want %q", got, want)
	}
}

func TestAgentPurchaseReplayPrice(t *testing.T) {
	order := Order{AgentTokenID: 7, ItemCode: "kit", Quantity: 2, Price: reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "coin", Amount: 60}, {Currency: "gem", Amount: 4}}}}
	req := PurchaseRequest{AgentTokenID: 7, Code: "kit", Quantity: 2, Price: &reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "gem", Amount: 2}, {Currency: "coin", Amount: 30}}}}
	if !order.matchesPurchase(&req) {
		t.Fatal("same price in different order")
	}
	req.Price.Currencies[0].Amount++
	if order.matchesPurchase(&req) {
		t.Fatal("changed price")
	}
	req.Price = &reward.Bundle{}
	if order.matchesPurchase(&req) {
		t.Fatal("missing currency")
	}
	order.Price = reward.Bundle{}
	if !order.matchesPurchase(&req) {
		t.Fatal("free order")
	}
	req.AgentTokenID++
	if order.matchesPurchase(&req) {
		t.Fatal("different key")
	}
}
