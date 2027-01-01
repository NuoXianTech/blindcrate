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

package agentmcp

import (
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop"
)

func TestShopProductsAndBudget(t *testing.T) {
	left := map[string]int64{"coin": 45}
	it := shop.ItemView{MaxQuantity: 5, Price: []reward.Line{{Currency: "coin", Amount: 20}}}
	p, ok := shopProduct(it, left)
	if !ok || p.MaxQuantity != 2 || len(p.UnitPrice) != 1 {
		t.Fatal(p)
	}
	if err := checkShopCost(reward.Bundle{Currencies: p.UnitPrice}, left); err != nil {
		t.Fatal(err)
	}
	for _, cost := range []reward.Bundle{
		{Currencies: []reward.CurrencyLine{{Currency: "coin", Amount: 46}}},
		{Currencies: []reward.CurrencyLine{{Currency: "gem", Amount: 1}}},
		{Items: []reward.ItemLine{{ItemID: 1, Quantity: 1}}},
	} {
		if checkShopCost(cost, left) == nil {
			t.Fatal(cost)
		}
	}
	it.Price = append(it.Price, reward.Line{ItemID: 1, Amount: 1})
	if _, ok := shopProduct(it, nil); ok {
		t.Fatal("item payment")
	}
	it.Price = nil
	if p, ok := shopProduct(it, left); !ok || p.MaxQuantity != 5 || p.UnitPrice == nil {
		t.Fatal(p)
	}
}

func TestShopAuthorizationAndRetry(t *testing.T) {
	c := caller{cfg: &settings.AgentSettings{Enabled: true, BuyShop: true}, token: &agent.Token{ID: 7, Limits: agent.Limits{BuyShop: true, DisablePVE: true}}}
	in := buyInput{RequestID: "buy_1", Code: "daily", Version: time.Now().UTC().Format(time.RFC3339Nano), UnitPrice: []reward.CurrencyLine{}, Quantity: 1}
	req, err := in.request(c)
	if err != nil || req.Guard == nil || req.Price == nil || req.AgentTokenID != 7 {
		t.Fatal(err)
	}
	retry, err := in.request(c)
	if err != nil || req.IdempotencyKey != retry.IdempotencyKey {
		t.Fatal(err)
	}
	c.token.ID++
	other, err := in.request(c)
	if err != nil || other.IdempotencyKey == req.IdempotencyKey {
		t.Fatal(err)
	}
	c.cfg.BuyShop = false
	if _, err := in.request(c); err == nil {
		t.Fatal("admin disabled")
	}
	c.cfg.BuyShop = true
	c.token.Limits.BuyShop = false
	if _, err := in.request(c); err == nil {
		t.Fatal("key disabled")
	}
	c.token.Limits.BuyShop = true
	for _, bad := range []func(*buyInput){
		func(i *buyInput) { i.UnitPrice = nil }, func(i *buyInput) { i.Quantity = 100 }, func(i *buyInput) { i.Version = "" }, func(i *buyInput) { i.RequestID = "" }, func(i *buyInput) { i.UnitPrice = []reward.CurrencyLine{{Currency: "coin", Amount: -1}} },
	} {
		input := in
		bad(&input)
		if _, err := input.request(c); err == nil {
			t.Fatal(input)
		}
	}
	fields := purchaseAudit(in, purchaseResult{Order: &shop.OrderView{ID: 12}, Replayed: true})
	if fields["order_id"] != "12" || fields["replayed"] != "true" || fields["product_code"] != "daily" || fields["quantity"] != "1" {
		t.Fatal(fields)
	}
}
