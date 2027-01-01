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

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop"
)

func TestAgentTransactionAudit(t *testing.T) {
	assets := []reward.Line{{Currency: "coin", Amount: 125, Decimals: 2, Name: "not logged"}, {ItemID: 9007199254740993, Amount: 2, ImageURL: "private"}}
	want := "coin 125、#9007199254740993 × 2"
	single := missionAudit(missionInput{Code: "daily"}, &mission.ClaimResult{Received: assets})
	batch := allMissionsAudit(struct{}{}, &mission.ClaimAllResult{ClaimedCount: 2, Received: assets})
	if single["rewards_received"] != want || batch["rewards_received"] != want {
		t.Fatal(single, batch)
	}

	purchase := purchaseResult{Order: &shop.OrderView{ID: 7, Status: shop.StatusPaid, Price: assets[:1], Goods: assets[1:]}}
	fields := purchaseAudit(buyInput{Quantity: 2}, purchase)
	if fields["paid"] != "coin 125" || fields["goods_received"] != "#9007199254740993 × 2" || fields["order_status"] != shop.StatusPaid {
		t.Fatal(fields)
	}
	purchase.Order.Price = nil
	if free := purchaseAudit(buyInput{}, purchase); free["paid"] != "0" {
		t.Fatal(free)
	}
	purchase.Replayed = true
	purchase.Order.Status = shop.StatusRefunded
	fields = purchaseAudit(buyInput{}, purchase)
	if fields["paid"] != "" || fields["goods_received"] != "" || fields["order_status"] != shop.StatusRefunded || fields["order_id"] != "7" {
		t.Fatal(fields)
	}

	sale := saleResult{Order: &inventory.SellOrderDetail{ID: 8, Incomes: []inventory.SellIncome{
		{Currency: "coin", Amount: 500, Fee: 10, BalanceAfter: 999}, {Currency: "gem", Amount: 2},
	}}}
	fields = saleAudit(saleInput{}, sale)
	if fields["sale_net"] != "coin 490、gem 2" || fields["sale_fees"] != "coin 10、gem 0" {
		t.Fatal(fields)
	}
	sale.Replayed = true
	fields = saleAudit(saleInput{}, sale)
	if fields["sale_net"] != "" || fields["sale_fees"] != "" || fields["order_id"] != "8" {
		t.Fatal(fields)
	}
}
