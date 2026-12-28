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
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
)

func TestAgentBudget(t *testing.T) {
	l := agent.Limits{DailySpend: map[string]int64{"coin": 100, "gem": 3}}
	entry := reward.Bundle{Currencies: []reward.CurrencyLine{{Currency: "coin", Amount: 10}, {Currency: "gem", Amount: 3}}}
	for _, tc := range []struct {
		carry, limit int64
		currency     string
		ok           bool
	}{
		{90, 0, "coin", true}, {91, 0, "coin", false}, {90, 89, "coin", false}, {1, 0, "unknown", false},
	} {
		l.MaxCarry = tc.limit
		if (BudgetReason(l, l.DailySpend, tc.currency, tc.carry, entry) == "") != tc.ok {
			t.Fatal(tc)
		}
	}
	if l.DailySpend["coin"] != 100 {
		t.Fatal("changed configured limit")
	}
}
func TestPracticePolicy(t *testing.T) {
	for _, practice := range []bool{true, false} {
		if acceptsPractice("practice_only", practice) != practice || acceptsPractice("reward_only", practice) == practice || !acceptsPractice("", practice) || acceptsPractice("unknown", practice) {
			t.Fatal(practice)
		}
	}
}
