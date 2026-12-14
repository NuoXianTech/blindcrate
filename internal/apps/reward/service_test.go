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
	"reflect"
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
)

func TestCheckFormat(t *testing.T) {
	got, err := CheckFormat(Bundle{
		Currencies: []CurrencyLine{{Currency: "gem", Amount: 2}, {Currency: "chip", Amount: 10}, {Currency: "chip", Amount: 5}},
		Items:      []ItemLine{{ItemID: 3, Quantity: 1}, {ItemID: 3, Quantity: 2}},
	})
	if err != nil {
		t.Fatalf("valid: got %v", err)
	}
	want := Bundle{
		Currencies: []CurrencyLine{{Currency: "chip", Amount: 15}, {Currency: "gem", Amount: 2}},
		Items:      []ItemLine{{ItemID: 3, Quantity: 3}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("valid: got %+v, want %+v", got, want)
	}

	manyCurrencies := make([]CurrencyLine, MaxLines+1)
	for i := range manyCurrencies {
		manyCurrencies[i] = CurrencyLine{Currency: "chip", Amount: 1}
	}
	cases := []struct {
		name   string
		bundle Bundle
		want   string
	}{
		{"too many currencies", Bundle{Currencies: manyCurrencies}, LinesTooMany},
		{"zero amount", Bundle{Currencies: []CurrencyLine{{Currency: "chip", Amount: 0}}}, AmountInvalid},
		{"negative quantity", Bundle{Items: []ItemLine{{ItemID: 1, Quantity: -1}}}, AmountInvalid},
		{"currency over max", Bundle{Currencies: []CurrencyLine{{Currency: "chip", Amount: wallet.MaxAmount + 1}}}, wallet.AmountInvalid},
		{"item over max", Bundle{Items: []ItemLine{{ItemID: 1, Quantity: inventory.MaxQuantity + 1}}}, inventory.QuantityInvalid},
	}
	for _, c := range cases {
		_, err := CheckFormat(c.bundle)
		var invalid *InvalidError
		if !errors.As(err, &invalid) || invalid.Reason != c.want {
			t.Errorf("%s: got %v, want InvalidError(%q)", c.name, err, c.want)
		}
	}
}

func TestBundleUsageSQL(t *testing.T) {
	got := bundleUsageSQL("shop_items", "price")
	if !strings.Contains(got, "FROM shop_items WHERE (price->'currencies') @> jsonb_build_array(jsonb_build_object('currency', ?::text))") {
		t.Errorf("unexpected sql: %s", got)
	}
}

func TestFormatLines(t *testing.T) {
	if got := FormatLines(nil); got != "" {
		t.Errorf("empty: got %q", got)
	}
	got := FormatLines([]Line{
		{Currency: "chip", Name: "筹码", Decimals: 2, Amount: 123450},
		{ItemID: 1, Name: "金宝箱", Amount: 2},
	})
	want := "筹码 1,234.50、金宝箱 ×2"
	if got != want {
		t.Errorf("FormatLines = %q, want %q", got, want)
	}
}
