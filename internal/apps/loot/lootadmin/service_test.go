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

package lootadmin

import (
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
)

func TestBuildLootEntries(t *testing.T) {
	valid := []LootPoolEntryRequest{
		{ItemID: 1, Weight: 10, MinQuantity: 1, MaxQuantity: inventory.MaxQuantity},
		{Currency: "chip", Weight: 20, MinQuantity: 100, MaxQuantity: wallet.MaxAmount},
	}
	entries, err := BuildLootEntries(7, valid)
	if err != nil {
		t.Fatalf("valid: got %v", err)
	}
	if len(entries) != 2 || entries[0].PoolID != 7 || entries[1].Currency != "chip" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	tooMany := make([]LootPoolEntryRequest, loot.MaxEntries+1)
	for i := range tooMany {
		tooMany[i] = LootPoolEntryRequest{Currency: "chip", Weight: 1, MinQuantity: 1, MaxQuantity: 1}
	}

	cases := []struct {
		name string
		req  []LootPoolEntryRequest
		want string
	}{
		{"too many", tooMany, loot.EntryTooMany},
		{"both targets", []LootPoolEntryRequest{{ItemID: 1, Currency: "chip", Weight: 1, MinQuantity: 1, MaxQuantity: 1}}, loot.EntryTargetInvalid},
		{"neither target", []LootPoolEntryRequest{{Weight: 1, MinQuantity: 1, MaxQuantity: 1}}, loot.EntryTargetInvalid},
		{"min gt max", []LootPoolEntryRequest{{Currency: "chip", Weight: 1, MinQuantity: 5, MaxQuantity: 4}}, loot.EntryRangeInvalid},
		{"item max over", []LootPoolEntryRequest{{ItemID: 1, Weight: 1, MinQuantity: 1, MaxQuantity: inventory.MaxQuantity + 1}}, inventory.QuantityInvalid},
		{"currency max over", []LootPoolEntryRequest{{Currency: "chip", Weight: 1, MinQuantity: 1, MaxQuantity: wallet.MaxAmount + 1}}, wallet.AmountInvalid},
	}
	for _, c := range cases {
		if _, err := BuildLootEntries(7, c.req); err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}
