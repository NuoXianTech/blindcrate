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

package auction

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEntryShortfall(t *testing.T) {
	entry := []venue.CostLine{
		{Currency: "coin", Amount: 10},
		{Currency: "gem", Amount: 5},
		{ItemID: 2, Name: "门票", Amount: 3},
	}
	original := slices.Clone(entry)
	for _, tc := range []struct {
		name                 string
		fee                  bool
		coins, gems, tickets int64
		funded               bool
		missing              []venue.CostLine
	}{
		{"exact", true, 110, 5, 3, true, nil},
		{"carry and tickets short", true, 105, 5, 1, false, []venue.CostLine{
			{Currency: "coin", Amount: 5}, {ItemID: 2, Name: "门票", Amount: 2},
		}},
		{"other currency short", true, 111, 4, 3, true, []venue.CostLine{{Currency: "gem", Amount: 1}}},
		{"no fee still needs carry", false, 99, 5, 3, false, []venue.CostLine{{Currency: "coin", Amount: 1}}},
		{"no fee exact", false, 100, 5, 3, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := entry
			if !tc.fee {
				lines = entry[1:]
			}
			got := entryShortfall(lines, "coin", 100, map[string]int64{"coin": tc.coins, "gem": tc.gems}, map[uint64]int64{2: tc.tickets})
			if got.Funded != tc.funded || !slices.Equal(got.Missing, tc.missing) || !slices.Equal(entry, original) {
				t.Fatalf("check = %+v, entry = %+v", got, entry)
			}
		})
	}
}

// 用只读查询回调模拟排队前后的资产变化，检查失败时不应尝试任何写入。
func TestEntryRecheck(t *testing.T) {
	tx, err := gorm.Open(postgres.New(postgres.Config{Conn: noopConnPool{}}), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	v := &venue.Venue{Code: "dock", IsEnabled: true, RankedEnabled: true, PveEnabled: true, BidCurrency: "coin",
		Requirements: condition.Open(),
		Auction:      venue.AuctionRule{StartPrice: 10, MaxCarry: 200, EntryFee: 10},
		EntryCost:    reward.Bundle{Items: []reward.ItemLine{{ItemID: 2, Quantity: 1}}},
	}
	vm := venueMode{kind: venue.ModeRanked, venue: v}
	balance := int64(110)
	items := []inventory.UserItem{{ItemID: 2, Quantity: 1}}
	assetReads := 0
	err = tx.Callback().Query().After("gorm:query").Register("test:entry", func(q *gorm.DB) {
		switch dest := q.Statement.Dest.(type) {
		case *[]CarryPreference:
			*dest = []CarryPreference{{Amount: 100}}
		case *[]wallet.Balance:
			assetReads++
			*dest = []wallet.Balance{{Currency: "coin", Balance: balance, Frozen: 500}}
		case *[]inventory.UserItem:
			assetReads++
			*dest = items
		default:
			t.Fatalf("unexpected query %T", dest)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Callback().Create().Before("gorm:create").Register("test:readonly", func(*gorm.DB) { t.Fatal("unexpected write") }); err != nil {
		t.Fatal(err)
	}

	player, err := vm.checkEntry(tx, 1, nil)
	if err != nil || player.Carry != 100 || player.IsPractice || player.EntryCost.IsEmpty() {
		t.Fatalf("precheck at exact balance: %+v, %v", player, err)
	}
	expectRejected := func(reason string) {
		t.Helper()
		check := func(err error) {
			t.Helper()
			var rejected *match.RejectedError
			if !errors.As(err, &rejected) || rejected.Code != "INSUFFICIENT_FUNDS" || rejected.Reason != reason {
				t.Fatalf("expected rejection %q, got %v", reason, err)
			}
		}
		check(vm.Admit(tx, &match.Match{ID: 1}, 1, nil))
		_, err := vm.checkEntry(tx, 1, nil)
		check(err)
	}
	balance--
	expectRejected(fmt.Sprintf(CarryShort, 100))
	balance++
	items = nil
	expectRejected(EntryCostShort)

	vm.kind = venue.ModePve
	v.Pve.PracticeOnly = true
	balance = 0
	assetReads = 0
	player, err = vm.checkEntry(tx, 1, nil)
	if err != nil || !player.IsPractice || player.Carry != 100 || !player.EntryCost.IsEmpty() || assetReads != 0 {
		t.Fatalf("practice: %+v, %v, asset reads = %d", player, err, assetReads)
	}
}
