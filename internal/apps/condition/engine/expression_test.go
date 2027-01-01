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

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const leaf = `{"fact":"stats.wins","operator":"gte","value":3}`

func group(op string, children ...string) string {
	return fmt.Sprintf(`{"op":"%s","children":[%s]}`, op, strings.Join(children, ","))
}
func repeated(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = leaf
	}
	return group("or", items...)
}

func checkProblem(t *testing.T, err error, code, path string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Path != path || p.Message == "" {
		t.Fatalf("got %#v, want %s at %q", err, code, path)
	}
}

func TestExpressionRoundTrip(t *testing.T) {
	open := group("and")
	raw, err := json.Marshal(Open())
	if err != nil || string(raw) != open {
		t.Fatalf("open: %s %v", raw, err)
	}
	if _, err = json.Marshal(Expression{}); err == nil {
		t.Fatal("zero expression must not open access")
	}
	for _, root := range []string{
		group("and"), leaf, group("or", leaf), group("none", leaf), group("not", leaf),
		`{"op":"at_least","count":1,"children":[` + leaf + `]}`,
		`{"op":"at_most","count":0,"children":[` + leaf + `]}`,
		`{"op":"exactly","count":0,"children":[` + leaf + `]}`,
		`{"fact":"match.active","operator":"eq","value":false}`,
	} {
		var d Expression
		if err := json.Unmarshal([]byte(root), &d); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(d)
		if err != nil || string(b) != root {
			t.Errorf("roundtrip %s: %s %v", root, b, err)
		}
	}
}

func TestStrictExpression(t *testing.T) {
	for _, c := range []struct{ raw, code, path string }{
		{`[]`, "invalid_node", ""},
		{`null`, "invalid_node", ""},
		{leaf + "{}", "invalid_expression", ""},
		{`{"version":1,"root":` + leaf + `}`, "unknown_field", "/root"},
		{`{"root":` + leaf + `}`, "unknown_field", "/root"},
		{`{"version":1,"op":"and","children":[]}`, "unknown_field", "/version"},
		{`{}`, "unknown_fact", "/fact"},
		{`{"type":"min_stat","params":{}}`, "unknown_field", "/type"},
		{`{"op":"and","children":[],"fact":"stats.wins"}`, "unknown_field", "/fact"},
		{`{"op":"and","op":"or","children":[]}`, "duplicate_key", "/op"},
		{`{"params":{"a/b~":0,"a\u002fb~":1}}`, "duplicate_key", "/params/a~1b~0"},
		{group("and", group("and")), "invalid_group", "/children/0/children"},
		{group("or"), "invalid_group", "/children"},
		{group("invalid", leaf), "invalid_group", "/op"},
		{group("not", leaf, leaf), "invalid_group", "/children"},
		{group("exactly", leaf), "invalid_group", "/count"},
		{`{"op":"at_least","count":0,"children":[` + leaf + `]}`, "invalid_group", "/count"},
		{`{"op":"exactly","count":2,"children":[` + leaf + `]}`, "invalid_group", "/count"},
		{`{"op":"or","count":1,"children":[` + leaf + `]}`, "invalid_group", "/count"},
		{`{"fact":"a.b","operator":"eq","value":1,"params":[]}`, "invalid_params", "/params"},
		{`{"fact":"a.b","operator":"eq"}`, "invalid_value", "/value"},
	} {
		_, err := Parse([]byte(c.raw))
		checkProblem(t, err, c.code, c.path)
	}
}

func TestLimits(t *testing.T) {
	depth := leaf
	for range MaxDepth - 1 {
		depth = group("not", depth)
	}
	// 1 个根 + 8 个组 + 7×31 + 30 个叶子。
	groups := []string{}
	for range 7 {
		groups = append(groups, repeated(31))
	}
	exact := group("and", append(groups, repeated(30))...)
	excess := group("and", append(groups, repeated(31))...)
	padded := leaf + strings.Repeat(" ", MaxBytes-len(leaf))
	for _, raw := range []string{depth, exact, repeated(32), padded} {
		if _, err := Parse([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	escaped := `{"fact":"test.text","operator":"eq","value":"` + strings.Repeat("<", MaxBytes/6+1) + `"}`
	for _, raw := range []string{group("not", depth), excess, repeated(33), padded + " ", escaped} {
		var p *Problem
		if _, err := Parse([]byte(raw)); !errors.As(err, &p) || p.Code != "limit_exceeded" {
			t.Fatalf("expected limit, got %v", err)
		}
	}
}

func FuzzExpression(f *testing.F) {
	f.Add(leaf)
	f.Add(group("not", leaf))
	f.Add(`{"version":1,"root":null}`)
	f.Fuzz(func(t *testing.T, raw string) {
		expr, err := Parse([]byte(raw))
		if err != nil {
			return
		}
		encoded, err := json.Marshal(expr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(encoded); err != nil {
			t.Fatal(err)
		}
	})
}
