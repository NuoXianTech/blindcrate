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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

type scope struct {
	Venue  string `json:"venue" label:"地图" binding:"required,max=32"`
	Mode   string `json:"mode" label:"模式" options:"ranked:排位,pve:人机" binding:"omitempty,oneof=ranked pve"`
	Period string `json:"period" label:"周期" binding:"omitempty,oneof=day week total season"`
}

var offline = errors.New("offline")

func (s *scope) Validate(_ *gorm.DB) (string, error) {
	switch s.Venue {
	case "missing":
		return "地图不存在", nil
	case "offline":
		return "", offline
	}
	return "", nil
}

func statsFact(key string) Fact[scope, int64] {
	return Fact[scope, int64]{
		Key: key, Label: "统计", Category: "对局", Kind: Integer, Scenes: []string{"venue.entry"},
		Collect: func(p scope) []Dependency {
			return []Dependency{{Source: key, Key: p.Venue + ":" + p.Mode + ":" + p.Period}}
		},
		Resolve: func(Reader, scope) (int64, error) { return 0, nil },
	}
}

func compile(r *Registry, root string) (*Plan, error) {
	d, err := Parse([]byte(root))
	if err != nil {
		return nil, err
	}
	return r.Compile(d, "venue.entry")
}

const wins = `{"fact":"stats.wins","params":{"venue":"dock","mode":"ranked","period":"week"},"operator":"gte","value":3}`
const matches = `{"fact":"stats.matches","params":{"venue":"dock","period":"total"},"operator":"gte","value":10}`

func TestMapPlan(t *testing.T) {
	var r Registry
	Register(&r, statsFact("stats.wins"))
	Register(&r, statsFact("stats.matches"))
	root := group("and", matches, group("or", wins, group("not", wins)))
	p, err := compile(&r, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateReferences(nil); err != nil {
		t.Fatal(err)
	}
	deps := p.Dependencies()
	want := []Dependency{{"stats.matches", "dock::total"}, {"stats.wins", "dock:ranked:week"}}
	if len(p.leaves) != 3 || !slices.Equal(deps, want) {
		t.Fatal(deps)
	}
	deps[0].Key = "bad"
	if !slices.Equal(p.Dependencies(), want) {
		t.Fatal("shared dependencies")
	}
	if _, err := r.Compile(Open(), "shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Compile(Expression{}, "shop"); err == nil {
		t.Fatal("accepted zero expression")
	}
	expr, err := Parse([]byte(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(nil, expr, "venue.entry"); err != nil {
		t.Fatal(err)
	}
	_, err = r.Compile(expr, "shop")
	checkProblem(t, err, "invalid_scene", "/children/0/fact")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			q, err := r.Compile(expr, "venue.entry")
			if err != nil || !slices.Equal(q.Dependencies(), want) {
				t.Errorf("concurrent compile: %v", err)
			}
		})
	}
	wg.Wait()
}

func TestTypedParameters(t *testing.T) {
	type window struct {
		Days   []int `json:"days" label:"星期" binding:"required,min=1,unique,dive,min=1,max=7"`
		Active bool  `json:"active" label:"启用"`
	}
	var r Registry
	Register(&r, Fact[window, bool]{
		Key: "time.window", Label: "时间窗口", Category: "时间", Kind: Boolean,
		Resolve:  func(_ Reader, p window) (bool, error) { return p.Active, nil },
		Describe: func(p window) string { return fmt.Sprint(p.Days) },
	})
	const rule = `{"fact":"time.window","params":{"days":[1,7],"active":false},"operator":"eq","value":false}`
	plan, err := compile(&r, rule)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.root
	actual, err := s.resolve(nil)
	if err != nil || !s.match(actual) || s.text != "不满足「[1 7]」" {
		t.Fatal(actual, err)
	}
	for _, bad := range []string{"[]", "[null]", "[1,1]", "[8]", "false", "[1.2]"} {
		if _, err := compile(&r, strings.Replace(rule, "[1,7]", bad, 1)); err == nil {
			t.Errorf("accepted days %s", bad)
		}
	}
}

func TestInvalidBranch(t *testing.T) {
	var r Registry
	Register(&r, statsFact("stats.wins"))
	for _, c := range []struct{ old, next, code, field string }{
		{"stats.wins", "stats.missing", "unknown_fact", "fact"},
		{"gte", "contains", "invalid_operator", "operator"},
		{"gte", "script", "invalid_operator", "operator"},
		{`"venue"`, `"Venue"`, "invalid_params", "params/Venue"},
		{`"dock"`, "null", "invalid_params", "params/venue"},
		{`"dock"`, "0", "invalid_params", "params/venue"},
		{`"ranked"`, `"unknown"`, "invalid_params", "params"},
		{`"value":3`, `"value":3.0`, "invalid_value", "value"},
		{`"value":3`, `"value":3e0`, "invalid_value", "value"},
		{`"value":3`, `"value":"3"`, "invalid_value", "value"},
		{`"value":3`, `"value":[3]`, "invalid_value", "value"},
		{`"value":3`, `"value":9007199254740992`, "invalid_value", "value"},
	} {
		bad := strings.Replace(wins, c.old, c.next, 1)
		_, err := compile(&r, group("or", wins, bad))
		checkProblem(t, err, c.code, "/children/1/"+c.field)
	}
	for _, name := range []string{"missing", "offline"} {
		p, err := compile(&r, strings.Replace(wins, "dock", name, 1))
		if err != nil {
			t.Fatal(err)
		}
		err = p.ValidateReferences(nil)
		if name == "missing" {
			checkProblem(t, err, "invalid_reference", "/params")
		} else if !errors.Is(err, offline) {
			t.Fatal(err)
		}
	}
}

func TestRegistry(t *testing.T) {
	var r Registry
	f := statsFact("stats.wins")
	Register(&r, f)
	f.Scenes[0] = "bad"
	for _, change := range []func(*Fact[scope, int64]){
		func(f *Fact[scope, int64]) {},
		func(f *Fact[scope, int64]) { f.Key = "bad" },
		func(f *Fact[scope, int64]) { f.Key = "test.bad"; f.Kind = String },
		func(f *Fact[scope, int64]) { f.Key = "test.bad"; f.Resolve = nil },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("expected registration failure")
				}
			}()
			next := f
			change(&next)
			Register(&r, next)
		}()
	}
	catalog, err := r.Catalog(nil, "venue.entry")
	if err != nil || len(catalog) != 1 {
		t.Fatal(err)
	}
	catalog[0].Fields[1].Options[0].Label = "bad"
	catalog[0].Operators[0] = Ne
	catalog[0].Scenes[0] = "bad"
	again, err := r.Catalog(nil, "venue.entry")
	if err != nil || len(again) != 1 || again[0].Fields[1].Options[0].Label != "排位" || again[0].Operators[0] != Eq {
		t.Fatal(again, err)
	}
	if other, err := r.Catalog(nil, "shop"); err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
}

func TestWideIntegers(t *testing.T) {
	type item struct {
		ID uint64 `json:"id" label:"物品" binding:"required"`
	}
	var r Registry
	Register(&r, Fact[item, int64]{Key: "item.count", Kind: Integer, Label: "数量", Category: "背包", Resolve: func(_ Reader, p item) (int64, error) { return int64(p.ID), nil }})
	const raw = `{"fact":"item.count","params":{"id":"18446744073709551615"},"operator":"between","value":["-9223372036854775808","9223372036854775807"]}`
	p, err := compile(&r, raw)
	if err != nil {
		t.Fatal(err)
	}
	id, err := p.root.resolve(nil)
	if err != nil || id != IntValue(-1) || !p.root.match(IntValue(-1<<63)) || !p.root.match(IntValue(1<<63-1)) {
		t.Fatal("precision loss")
	}
	for _, id := range []string{"-1", "0", "9007199254740992", `"18446744073709551616"`, `"01"`} {
		if _, err := compile(&r, strings.Replace(raw, `"18446744073709551615"`, id, 1)); err == nil {
			t.Fatal(id)
		}
	}
}

func TestOperators(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	const target = `"2026-01-02T00:00:00Z"`
	for _, c := range []struct {
		kind    Kind
		op      Operator
		raw     string
		yes, no Value
	}{
		{Boolean, Eq, "false", BoolValue(false), BoolValue(true)}, {Boolean, Ne, "true", BoolValue(false), BoolValue(true)},
		{Money, Gte, "3", IntValue(3), IntValue(2)}, {Integer, Lte, "3", IntValue(3), IntValue(4)},
		{Integer, Gt, "3", IntValue(4), IntValue(3)}, {Integer, Lt, "3", IntValue(2), IntValue(3)},
		{Integer, Eq, "3", IntValue(3), IntValue(4)}, {Integer, Ne, "3", IntValue(4), IntValue(3)},
		{Integer, Between, "[3,5]", IntValue(5), IntValue(6)},
		{Enum, In, `["a","b"]`, TextValue("a"), TextValue("c")}, {String, NotIn, `["a"]`, TextValue("c"), TextValue("a")},
		{String, Eq, `"a"`, TextValue("a"), TextValue("b")}, {String, Ne, `"a"`, TextValue("b"), TextValue("a")},
		{Timestamp, After, target, TimeValue{Time: at.Add(time.Second)}, TimeValue{Time: at}},
		{Timestamp, Before, target, TimeValue{Time: at.Add(-time.Second)}, TimeValue{Time: at}},
		{Timestamp, Between, `["2026-01-02T00:00:00Z","2026-01-02T08:00:00+08:00"]`, TimeValue{Time: at}, TimeValue{Time: at.Add(time.Second)}},
		{Set, Contains, `"a"`, TextList{"a"}, TextList{"b"}},
		{Set, ContainsAny, `["a","b"]`, TextList{"b"}, TextList{}},
		{Set, ContainsAll, `["a","b"]`, TextList{"b", "a"}, TextList{"b"}},
	} {
		t.Run(fmt.Sprintf("%s/%s", c.kind, c.op), func(t *testing.T) {
			pred, value := comparison(c.kind, c.op, []byte(c.raw), []string{"a", "b", "c"})
			if pred == nil || !pred(c.yes) || pred(c.no) || pred(nil) {
				t.Fatalf("%+v", c)
			}
			raw, err := json.Marshal(value)
			if err != nil || string(raw) != c.raw {
				t.Fatalf("target: %s, %v", raw, err)
			}
		})
	}
	for _, c := range []struct {
		k Kind
		o Operator
		v string
	}{
		{Boolean, Eq, `"true"`}, {Integer, Between, "[3]"}, {Money, Between, "[3,2]"},
		{Timestamp, After, `"today"`}, {Enum, Eq, `"z"`}, {String, In, "[]"}, {Set, ContainsAny, `["a","a"]`},
	} {
		if test, _ := comparison(c.k, c.o, []byte(c.v), []string{"a"}); test != nil {
			t.Fatal(c)
		}
	}
}
