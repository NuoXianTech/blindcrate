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

// Package engine 提供条件表达式的严格解析、事实注册和计划编译。
package engine

import (
	"encoding/json"
	"testing"
)

func TestSimulatedFacts(t *testing.T) {
	var r Registry
	f := statsFact("stats.wins")
	f.Resolve = func(Reader, scope) (int64, error) { t.Fatal("simulation attempted real read"); return 0, nil }
	Register(&r, f)
	p, err := compile(&r, group("and", wins, group("not", wins)))
	if err != nil {
		t.Fatal(err)
	}
	const first = "/children/0"
	const second = "/children/1/children/0"
	values := map[string]json.RawMessage{first: []byte("3"), second: []byte("3")}
	report, err := p.Simulate(values)
	if err != nil || report.Result.Met || report.Result.Matched != 1 || len(report.Entries) != 4 || !report.Result.Children[0].Met {
		t.Fatalf("%+v %v", report, err)
	}
	for _, bad := range []string{"4", "true", "null", "1.2", "9007199254740992"} {
		values[second] = []byte(bad)
		if _, err := p.Simulate(values); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	delete(values, second)
	if _, err := p.Simulate(values); err == nil {
		t.Fatal("missing current accepted")
	}
}

func TestSimulationKinds(t *testing.T) {
	for _, tc := range []struct {
		kind           Kind
		valid, invalid string
	}{
		{Integer, `"9223372036854775807"`, `"42"`},
		{Money, `0`, `-1.2`},
		{Boolean, `false`, `0`},
		{Enum, `"a"`, `"b"`},
		{String, `""`, `1`},
		{Set, `["a","b"]`, `["a","a"]`},
		{Timestamp, `"2026-02-01T00:00:00Z"`, `"2026-02-01"`},
	} {
		meta := Metadata{Kind: tc.kind, Choices: []string{"a"}}
		if _, ok := simulatedValue(meta, []byte(tc.valid)); !ok {
			t.Errorf("rejected %s", tc.valid)
		}
		if _, ok := simulatedValue(meta, []byte(tc.invalid)); ok {
			t.Errorf("accepted %s", tc.invalid)
		}
	}
}
