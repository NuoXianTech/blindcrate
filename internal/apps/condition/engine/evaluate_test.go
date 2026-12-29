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
	"math/bits"
	"reflect"
	"strings"
	"testing"
	"time"
)

func mustPlan(t testing.TB, r *Registry, raw string) *Plan {
	t.Helper()
	plan, err := compile(r, raw)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

type flagParams struct {
	Key string `json:"key" label:"键" binding:"required"`
}

func flag(key string) string {
	return fmt.Sprintf(`{"fact":"test.flag","params":{"key":%q},"operator":"eq","value":true}`, key)
}

func flagFact() Fact[flagParams, bool] {
	dep := func(p flagParams) Dependency { return Dependency{"flags", p.Key} }
	return Fact[flagParams, bool]{
		Key: "test.flag", Category: "测试", Label: "标记", Kind: Boolean,
		Collect:  func(p flagParams) []Dependency { return []Dependency{dep(p)} },
		Resolve:  func(r Reader, p flagParams) (bool, error) { return Read[bool](r, dep(p)) },
		Describe: func(p flagParams) string { return p.Key },
	}
}

// 穷举所有输入与计数组合法阈值，对照独立的真值定义检查短路和完整求值。
func TestTruthTables(t *testing.T) {
	var r Registry
	Register(&r, flagFact())
	for n := 0; n <= 5; n++ {
		children := make([]string, n)
		for i := range children {
			children[i] = flag(fmt.Sprint(i))
		}
		for _, op := range []string{"and", "or", "not", "none", "at_least", "at_most", "exactly"} {
			if n == 0 && op != "and" || op == "not" && n != 1 {
				continue
			}
			counted := op == "at_least" || op == "at_most" || op == "exactly"
			for count := 0; count <= n; count++ {
				if !counted && count > 0 || op == "at_least" && count == 0 {
					continue
				}
				raw := group(op, children...)
				if counted {
					raw = fmt.Sprintf(`{"op":%q,"count":%d,"children":[%s]}`, op, count, strings.Join(children, ","))
				}
				plan := mustPlan(t, &r, raw)
				for mask := 0; mask < 1<<n; mask++ {
					data := Snapshot{}
					for i := range children {
						data[Dependency{"flags", fmt.Sprint(i)}] = Sample(mask&(1<<i) != 0)
					}
					k := bits.OnesCount(uint(mask))
					want := map[string]bool{"and": k == n, "or": k > 0, "not": k == 0, "none": k == 0, "at_least": k >= count, "at_most": k <= count, "exactly": k == count}[op]
					session := func() *Session { return NewSimulation(time.Time{}, data) }
					check, err := session().Check(plan)
					if err != nil || check.Met != want || (check.Failure == nil) != want {
						t.Fatalf("%s mask=%b want=%v check=%+v err=%v", raw, mask, want, check, err)
					}
					full, err := session().Explain(plan)
					if err != nil || full.Met != want || full.Matched != k || full.Total != n || len(full.Children) != n {
						t.Fatalf("%s mask=%b full=%+v err=%v", raw, mask, full, err)
					}
					trace, err := session().Trace(plan)
					if err != nil || !reflect.DeepEqual(trace.Result, full) || len(trace.Entries) != n+1 {
						t.Fatalf("%s trace=%+v err=%v", raw, trace, err)
					}
				}
			}
		}
	}
}

func TestShortCircuit(t *testing.T) {
	var r Registry
	Register(&r, flagFact())
	a, b, missing := flag("a"), flag("b"), flag("missing")
	sim := NewSimulation(time.Time{}, Snapshot{{"flags", "a"}: Sample(true), {"flags", "b"}: Sample(false)})
	for _, tc := range []struct {
		raw  string
		met  bool
		path string
	}{
		{group("and", a, group("and", b, missing)), false, "/children/1/children/0"},
		{group("or", a, missing), true, ""},
		{group("none", a, missing), false, ""},
		{group("and", group("or", b, b), missing), false, "/children/0"},
		{`{"op":"at_least","count":2,"children":[` + b + "," + missing + "]}", false, ""},
		{`{"op":"at_most","count":0,"children":[` + a + "," + missing + "]}", false, ""},
		{`{"op":"exactly","count":1,"children":[` + a + "," + a + "," + missing + "]}", false, ""},
	} {
		plan := mustPlan(t, &r, tc.raw)
		d, err := sim.Check(plan)
		if err != nil || d.Met != tc.met || !d.Met && (d.Failure == nil || d.Failure.Path != tc.path || d.Failure.Text == "") {
			t.Fatalf("%s: %+v %v", tc.raw, d, err)
		}
		if _, err = sim.Explain(plan); !errors.Is(err, ErrMissingData) {
			t.Fatalf("full evaluation must read missing key: %v", err)
		}
	}
}

func TestReadErrorCannotPass(t *testing.T) {
	var r Registry
	Register(&r, flagFact())
	for _, op := range []string{"not", "none", "or", "and"} {
		plan := mustPlan(t, &r, group(op, flag("x")))
		for _, data := range []Snapshot{nil, {{"flags", "x"}: Sample(123)}} {
			sim := NewSimulation(time.Time{}, data)
			d, err := sim.Check(plan)
			var e *EvalError
			if !errors.As(err, &e) || e.Path != "/children/0" || d.Met || d.Failure != nil {
				t.Fatalf("%s: %v %+v", op, err, d)
			}
			report, err := sim.Trace(plan)
			if err == nil || report.Result != nil || !report.Entries[0].Failed || !report.Entries[1].Failed {
				t.Fatalf("invalid failure trace %v", report)
			}
			if result, err := sim.Explain(plan); err == nil || result != nil {
				t.Fatal("unexpected result", result)
			}
		}
	}
}

func TestFailureDescription(t *testing.T) {
	var r Registry
	Register(&r, flagFact())
	s := NewSimulation(time.Time{}, Snapshot{
		{"flags", "已验证邮箱"}: Sample(false),
		{"flags", "有通行证"}:  Sample(false),
	})
	p := mustPlan(t, &r, group("and", group("or", flag("已验证邮箱"), flag("有通行证"))))
	d, err := s.Check(p)
	if err != nil || d.Failure == nil || d.Failure.Path != "/children/0" ||
		d.Failure.Text != "至少满足一项（已验证邮箱，有通行证）" {
		t.Fatalf("failure: %+v, err: %v", d.Failure, err)
	}
}

func TestResultIsolation(t *testing.T) {
	var r Registry
	hidden := flagFact()
	hidden.HideCurrent = true
	Register(&r, hidden)
	Register(&r, Fact[struct{}, []string]{Key: "test.set", Label: "集合", Category: "测试", Kind: Set, Resolve: func(Reader, struct{}) ([]string, error) { return []string{"a", "b"}, nil }})
	Register(&r, Fact[struct{}, int64]{Key: "test.money", Label: "余额", Category: "测试", Kind: Money, Resolve: func(Reader, struct{}) (int64, error) { return 1 << 60, nil }})
	p := mustPlan(t, &r, `{"op":"exactly","count":2,"children":[`+flag("private")+`,{"fact":"test.set","operator":"contains_all","value":["a","b"]},{"fact":"test.money","operator":"gte","value":1}]}`)
	s := NewSimulation(time.Time{}, Snapshot{{"flags", "private"}: Sample(false)})
	a, err := s.Explain(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(a)
	if err != nil || !a.Met || a.Children[0].Current != nil || !strings.Contains(string(b), `"current":"1152921504606846976"`) {
		t.Fatal(string(b), err)
	}
	*a.Count = 0
	a.Children[1].Current.(TextList)[0] = "bad"
	a.Children[1].Value.(TextList)[0] = "bad"
	again, err := s.Explain(p)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(again)
	if err != nil || string(b) != string(after) {
		t.Fatal("result mutated cache", string(after), err)
	}
}
