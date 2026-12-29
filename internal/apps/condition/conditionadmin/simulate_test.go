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

package conditionadmin

import (
	"encoding/json"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
)

func TestSimulationRequest(t *testing.T) {
	const leaf = `{"fact":"account.age_days","operator":"gte","value":30}`
	req := SimulationRequest{Scene: condition.Entry, Expression: []byte(leaf), Values: map[string]json.RawMessage{"": []byte("12")}}
	report, err := req.evaluate(nil)
	if err != nil || report.Result.Met || report.Result.Current != int64(12) {
		t.Fatalf("report %+v error %v", report, err)
	}
	for _, invalid := range []SimulationRequest{
		{Scene: condition.Entry, Expression: []byte(leaf)},
		{Scene: condition.Entry, Expression: []byte(leaf), Values: req.Values, UserID: "1"},
		{Scene: condition.Entry, Expression: []byte(leaf), UserID: "0"},
		{Scene: condition.Entry, Expression: []byte("[]"), Values: req.Values},
		{Scene: condition.Entry, Expression: []byte(leaf), Values: map[string]json.RawMessage{}},
	} {
		if _, err := invalid.evaluate(nil); fault.KindOf(err) != fault.KindInvalid {
			t.Errorf("expected validation error, got %v", err)
		}
	}
}
