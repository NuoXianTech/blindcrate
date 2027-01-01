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
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func mapRegistry() *Registry {
	var r Registry
	for _, metric := range []string{"stats.matches", "stats.wins"} {
		f := statsFact(metric)
		dep := func(p scope) Dependency {
			return Dependency{"stats", strings.Join([]string{metric, p.Venue, p.Mode, p.Period}, "/")}
		}
		f.Collect = func(p scope) []Dependency { return []Dependency{dep(p)} }
		f.Resolve = func(r Reader, p scope) (int64, error) { return Read[int64](r, dep(p)) }
		f.Describe = func(p scope) string { return p.Venue + " " + metric }
		Register(&r, f)
	}
	Register(&r, flagFact())
	return &r
}

func TestMapUnlock(t *testing.T) {
	r := mapRegistry()
	plan := mustPlan(t, r, group("and", matches, group("or", wins, flag("pass"))))
	for _, tc := range []struct {
		played, won int64
		pass, want  bool
	}{
		{9, 3, true, false}, {10, 2, false, false}, {10, 3, false, true}, {10, 0, true, true},
	} {
		data := Snapshot{
			{"stats", "stats.matches/dock//total"}:   Sample(tc.played),
			{"stats", "stats.wins/dock/ranked/week"}: Sample(tc.won),
			{"flags", "pass"}:                        Sample(tc.pass),
		}
		s := NewSimulation(time.Time{}, data)
		clear(data)
		d, err := s.Check(plan)
		if err != nil || d.Met != tc.want {
			t.Fatalf("check %+v: %v %+v", tc, err, d)
		}
		result, err := s.Explain(plan)
		if err != nil || result.Met != tc.want || result.Children[0].Current != IntValue(tc.played) || result.Children[1].Children[0].Current != IntValue(tc.won) {
			t.Fatalf("explain %+v: %v %+v", tc, err, result)
		}
	}
}

func TestBatchAndCache(t *testing.T) {
	var providers Providers
	r := mapRegistry()
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	req := Request{Tx: &gorm.DB{}, UserID: 42, Now: now}
	var calls [][]string
	RegisterProvider(&providers, "stats", func(got Request, keys []string) (map[string]int64, error) {
		if got != req {
			t.Fatalf("wrong snapshot %+v", got)
		}
		calls = append(calls, slices.Clone(keys))
		result := map[string]int64{}
		for _, key := range keys {
			result[key] = 10
		}
		return result, nil
	})
	a := mustPlan(t, r, group("and", matches, wins))
	b := mustPlan(t, r, strings.Replace(matches, "10", "11", 1))
	c := mustPlan(t, r, strings.Replace(wins, "dock", "pier", 1))
	s := providers.NewSession(req)
	results, err := s.ExplainAll(a, b, a)
	if err != nil || len(results) != 3 || !results[0].Met || results[1].Met || !results[2].Met {
		t.Fatal(results, err)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{"stats.matches/dock//total", "stats.wins/dock/ranked/week"}) {
		t.Fatal(calls)
	}
	if err := s.Prepare(a, b, c); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !slices.Equal(calls[1], []string{"stats.wins/pier/ranked/week"}) {
		t.Fatal(calls)
	}
	report, err := s.Trace(c)
	if err != nil || report.Entries[0].Cached || !report.Entries[0].Reads[0].Cached {
		t.Fatal(report, err)
	}
	again, err := s.Trace(b)
	if err != nil || !again.Entries[0].Cached || again.Result.Met || len(calls) != 2 {
		t.Fatal(again, err)
	}
	fresh := providers.NewSession(req)
	report, err = fresh.Trace(a)
	if err != nil || len(calls) != 4 || report.Entries[1].Reads[0].Cached || report.Entries[1].Reads[0].Source != "stats" || report.Entries[1].Path != "/children/0" {
		t.Fatal(report, err)
	}
}

func TestBatchFailureAtomic(t *testing.T) {
	var providers Providers
	r := mapRegistry()
	p := mustPlan(t, r, group("and", matches, flag("pass")))
	calls := 0
	RegisterProvider(&providers, "stats", func(req Request, keys []string) (map[string]int64, error) {
		calls++
		return map[string]int64{keys[0]: 10}, nil
	})
	RegisterProvider(&providers, "flags", func(req Request, keys []string) (map[string]bool, error) {
		switch calls {
		case 1:
			return nil, offline
		case 2:
			return nil, nil
		default:
			return map[string]bool{"pass": false}, nil
		}
	})
	s := providers.NewSession(Request{})
	if results, err := s.ExplainAll(p); !errors.Is(err, offline) || results != nil {
		t.Fatal(results, err)
	}
	if err := s.Prepare(p); !errors.Is(err, ErrMissingData) {
		t.Fatal(err)
	}
	full, err := s.Explain(p)
	if err != nil || full.Met || calls != 3 || full.Children[1].Current != BoolValue(false) {
		t.Fatal(err, full, calls)
	}
}

func TestSessionIsolation(t *testing.T) {
	var providers Providers
	var r Registry
	f := flagFact()
	f.Resolve = func(reader Reader, p flagParams) (bool, error) {
		v, err := Read[bool](reader, Dependency{"flags", p.Key})
		return v && reader.Now().Hour() == 12, err
	}
	Register(&r, f)
	RegisterProvider(&providers, "flags", func(req Request, keys []string) (map[string]bool, error) {
		return map[string]bool{"a": req.UserID%2 == 0}, nil
	})
	plan := mustPlan(t, &r, flag("a"))
	var wg sync.WaitGroup
	for i := 1; i <= 40; i++ {
		wg.Go(func() {
			now := time.Date(2026, 1, 2, 12+i%3, 0, 0, 0, time.UTC)
			s := providers.NewSession(Request{UserID: uint64(i), Now: now})
			for range 3 {
				d, err := s.Check(plan)
				if err != nil || d.Met != (i%6 == 0) {
					t.Errorf("user %d: %v %+v", i, err, d)
				}
			}
		})
	}
	wg.Wait()
}

func TestUndeclaredDependency(t *testing.T) {
	var r Registry
	f := flagFact()
	f.Collect = nil
	f.Resolve = func(reader Reader, p flagParams) (bool, error) {
		_, _ = reader.lookup(Dependency{"flags", p.Key})
		return true, nil
	}
	Register(&r, f)
	plan := mustPlan(t, &r, flag("a"))
	sim := NewSimulation(time.Time{}, Snapshot{{"flags", "a"}: Sample(true)})
	if decision, err := sim.Check(plan); err == nil || decision.Met {
		t.Fatal("undeclared read accepted")
	}
}

func TestInvalidPlan(t *testing.T) {
	s := NewSimulation(time.Time{}, nil)
	for _, p := range []*Plan{nil, {}} {
		if _, err := s.Check(p); !errors.Is(err, ErrInvalidPlan) {
			t.Fatal(err)
		}
		if _, err := s.Explain(p); !errors.Is(err, ErrInvalidPlan) {
			t.Fatal(err)
		}
		if _, err := s.Trace(p); !errors.Is(err, ErrInvalidPlan) {
			t.Fatal(err)
		}
	}
}

func BenchmarkExplainMaps(b *testing.B) {
	var providers Providers
	RegisterProvider(&providers, "stats", func(_ Request, keys []string) (map[string]int64, error) {
		result := make(map[string]int64, len(keys))
		for _, key := range keys {
			result[key] = 10
		}
		return result, nil
	})
	r := mapRegistry()
	var plans []*Plan
	for i := range 30 {
		raw := strings.ReplaceAll(group("and", matches, wins), "dock", fmt.Sprintf("map%d", i))
		plans = append(plans, mustPlan(b, r, raw))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := providers.NewSession(Request{UserID: 1}).ExplainAll(plans...); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPlanReusesDescriptionAcrossPlayers(t *testing.T) {
	var r Registry
	f := statsFact("stats.wins")
	descriptions := 0
	f.Resolve = func(reader Reader, p scope) (int64, error) { return Read[int64](reader, f.Collect(p)[0]) }
	f.Describe = func(p scope) string {
		descriptions++
		return p.Venue + " 胜利次数"
	}
	Register(&r, f)
	plan := mustPlan(t, &r, wins)
	for _, n := range []int64{2, 3} {
		session := NewSimulation(time.Time{}, Snapshot{plan.deps[0]: Sample(n)})
		result, err := session.Explain(plan)
		if err != nil || result.Text != "dock 胜利次数至少 3" || result.Met != (n >= 3) || result.Current != IntValue(n) {
			t.Fatal(result, err)
		}
	}
	if descriptions != 1 {
		t.Fatalf("generated description %d times", descriptions)
	}
}
