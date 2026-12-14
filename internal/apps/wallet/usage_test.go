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

package wallet

import (
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestRegisterCurrencyUsageValidation(t *testing.T) {
	prev := currencyUsages
	t.Cleanup(func() { currencyUsages = prev })
	currencyUsages = nil

	RegisterCurrencyColumn("test_items", "sell_currency")
	if len(currencyUsages) != 1 || currencyUsages[0].name != "test_items.sell_currency" {
		t.Fatalf("unexpected registered usages: %+v", currencyUsages)
	}

	panicCases := []struct {
		name string
		fn   func()
	}{
		{"duplicate column", func() { RegisterCurrencyColumn("test_items", "sell_currency") }},
		{"bad table", func() { RegisterCurrencyColumn("BadTable", "col") }},
		{"sql injection column", func() { RegisterCurrencyColumn("items", "col; DROP TABLE users") }},
		{"empty name", func() { RegisterCurrencyUsage("", func(*gorm.DB, string) (bool, error) { return false, nil }) }},
		{"nil check", func() { RegisterCurrencyUsage("custom", nil) }},
		{"duplicate custom", func() {
			RegisterCurrencyUsage("custom_dup", func(*gorm.DB, string) (bool, error) { return false, nil })
			RegisterCurrencyUsage("custom_dup", func(*gorm.DB, string) (bool, error) { return false, nil })
		}},
	}
	for _, c := range panicCases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: expected panic", c.name)
				}
			}()
			c.fn()
		}()
	}
}

func TestIsCurrencyUsedByShortCircuit(t *testing.T) {
	calls := 0
	entries := []currencyUsageEntry{
		{name: "first", check: func(_ *gorm.DB, code string) (bool, error) {
			calls++
			return code == "chip", nil
		}},
		{name: "second", check: func(_ *gorm.DB, _ string) (bool, error) {
			calls++
			return false, errors.New("should not run on hit")
		}},
	}

	used, err := isCurrencyUsedBy(nil, "chip", entries)
	if err != nil || !used || calls != 1 {
		t.Fatalf("hit: got (%v, %v) calls=%d, want (true, nil) calls=1", used, err, calls)
	}

	calls = 0
	used, err = isCurrencyUsedBy(nil, "gold", entries)
	if err == nil || used || calls != 2 {
		t.Fatalf("miss then error: got (%v, %v) calls=%d, want (false, err) calls=2", used, err, calls)
	}
}
