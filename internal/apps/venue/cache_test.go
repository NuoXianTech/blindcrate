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

package venue

import (
	"encoding/json"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
)

func TestCloneVenueIsolatesNestedSlices(t *testing.T) {
	orig := Venue{
		Code: "dock",
		EntryCost: reward.Bundle{
			Currencies: []reward.CurrencyLine{{Currency: "gold", Amount: 100}},
			Items:      []reward.ItemLine{{ItemID: 1, Quantity: 2}},
		},
		Requirements: condition.Open(),
		Lots: LotRule{
			Tiers: []Tier{{
				Code: "standard",
				Depot: DepotRule{
					Slots:  []Slot{{Pool: "p1", Min: 1, Max: 2, Chance: 10000}},
					Swings: []Swing{{Factor: 10000, Weight: 1}},
				},
			}},
		},
		Auction:     AuctionRule{QuickWin: []int32{20000}},
		Bots:        BotRule{Pve: []bot.Weight{{Persona: "steady", Weight: 10}}},
		Consumables: ConsumableRule{Allowed: []uint64{7}},
		Host:        HostRule{Personas: []string{"steady"}},
		Simulation:  Simulation{Tiers: []TierStats{{Code: "standard"}}},
	}

	cloned := cloneVenue(orig)
	cloned.EntryCost.Currencies[0].Amount = 999
	if err := json.Unmarshal([]byte(`{"fact":"account.email_verified","operator":"eq","value":true}`), &cloned.Requirements); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(orig.Requirements)
	if err != nil || string(raw) != `{"op":"and","children":[]}` {
		t.Fatal(string(raw), err)
	}
	cloned.Lots.Tiers[0].Depot.Slots[0].Pool = "mutated"
	cloned.Auction.QuickWin[0] = 1
	cloned.Bots.Pve[0].Persona = "mutated"
	cloned.Consumables.Allowed[0] = 99
	cloned.Host.Personas[0] = "sly"
	cloned.Simulation.Tiers[0].Code = "mutated"

	if orig.EntryCost.Currencies[0].Amount != 100 ||

		orig.Lots.Tiers[0].Depot.Slots[0].Pool != "p1" ||
		orig.Auction.QuickWin[0] != 20000 ||
		orig.Bots.Pve[0].Persona != "steady" ||
		orig.Consumables.Allowed[0] != 7 ||
		orig.Host.Personas[0] != "steady" ||
		orig.Simulation.Tiers[0].Code != "standard" {
		t.Fatalf("cloneVenue leaked mutation back to original: %+v", orig)
	}
}
