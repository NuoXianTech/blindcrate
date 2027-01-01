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

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
)

func TestCollectionProtection(t *testing.T) {
	for _, keep := range []bool{true, false} {
		page := collection{KeepOne: keep, Items: []collectible{
			{ItemID: 1, Quantity: 1, SellPrice: 10},
			{ItemID: 3, Quantity: 5, SellPrice: 20},
			{ItemID: 4, Quantity: 3},
			{ItemID: 6, Quantity: inventory.MaxQuantity + 2, SellPrice: 1},
			{ItemID: 7, Quantity: 8, SellPrice: 20},
		}}
		page.prepare(4)
		reserve := int64(0)
		if keep {
			reserve = 1
		}
		if len(page.Items) != 4 || page.NextAfterID != 6 || page.Items[0].MaxSell != 1-reserve || page.Items[1].MaxSell != 5-reserve || page.Items[2].MaxSell != 0 || page.Items[3].MaxSell != inventory.MaxQuantity {
			t.Fatal(page)
		}
	}
}

func TestSaleAuditAndRecovery(t *testing.T) {
	in := saleInput{RequestID: "sale_1", Items: []inventory.SellItemsRequestItem{{ItemID: 7}, {ItemID: 9}}}
	out := saleResult{Order: &inventory.SellOrderDetail{ID: 13, KeepOneCollectible: true, Items: []inventory.SellOrderItem{{ItemID: 7, Quantity: 3}, {ItemID: 9, Quantity: 1}}}, Replayed: true}
	fields := saleAudit(in, out)
	if fields["sold_items"] != "#7 × 3、#9 × 1" || fields["sold_quantity"] != "4" || fields["item_kinds"] != "2" || fields["keep_one_collectible"] != "true" || fields["order_id"] != "13" || fields["replayed"] != "true" {
		t.Fatal(fields)
	}
	for _, msg := range []string{playersettings.Changed, inventory.CollectibleReserved, inventory.SellFeeRateChanged, inventory.SellPriceChanged} {
		if f := failureOf(fault.Conflict(msg)); f.Next != "list_collectibles" || f.Retryable {
			t.Fatal(f)
		}
	}
}
