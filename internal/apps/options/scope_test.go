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

package options

import (
	"encoding/json"
	"testing"
)

func TestScopeModes(t *testing.T) {
	for _, tc := range []struct {
		raw         string
		dock, other bool
	}{
		{`{"mode":"all"}`, true, true},
		{`{"mode":"none"}`, false, false},
		{`{"mode":"include","values":["dock"]}`, true, false},
		{`{"mode":"exclude","values":["dock"]}`, false, true},
	} {
		var s Scope[Code]
		if err := json.Unmarshal([]byte(tc.raw), &s); err != nil {
			t.Fatal(err)
		}
		if s.Allows("dock") != tc.dock || s.Allows("new") != tc.other || s.Allows("") {
			t.Fatal(tc.raw)
		}
		b, err := json.Marshal(s)
		if err != nil || string(b) != tc.raw {
			t.Fatal(string(b), err)
		}
	}
}

func TestInvalidScopes(t *testing.T) {
	for _, raw := range []string{
		`"dock,pier"`, `["dock"]`, `null`, `{}`, `{"mode":"other"}`,
		`{"mode":"include"}`, `{"mode":"exclude","values":[]}`,
		`{"mode":"include","values":["dock","dock"]}`,
		`{"mode":"include","values":[" dock"]}`, `{"mode":"include","values":[null]}`,
		`{"mode":"none","mode":"all"}`, `{"Mode":"all"}`, `{"mode":"all","extra":true}`,
		`{"mode":"all","values":null}`, `{"mode":"none","values":[]}`,
		`{"mode":"include","values":[],"values":["dock"]}`,
	} {
		var s Scope[Code]
		if json.Unmarshal([]byte(raw), &s) == nil || s.Allows("dock") {
			t.Fatalf("accepted %s", raw)
		}
	}
	var zero Scope[Code]
	if _, err := json.Marshal(zero); err == nil {
		t.Fatal("missing scope serialized")
	}
}

func TestScopeIntersection(t *testing.T) {
	keys := []Code{"dock", "pier"}
	player, err := NewScope(Include, keys)
	if err != nil {
		t.Fatal(err)
	}
	keys[0] = "new"
	player.Values()[1] = "new"
	admin, err := NewScope(Exclude, []Code{"pier"})
	if err != nil {
		t.Fatal(err)
	}
	allowed := admin.Intersect(player).Allows
	if !allowed("dock") || allowed("pier") || allowed("new") {
		t.Fatal("scope widened")
	}
}

func TestResourceID(t *testing.T) {
	const raw = `{"mode":"include","values":["18446744073709551615"]}`
	var s Scope[ID]
	if err := json.Unmarshal([]byte(raw), &s); err != nil || !s.Allows(^ID(0)) {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil || string(b) != raw {
		t.Fatal(string(b), err)
	}
	for _, v := range []string{`1`, `"0"`, `"01"`, `"-1"`, `"18446744073709551616"`} {
		var id ID
		if json.Unmarshal([]byte(v), &id) == nil {
			t.Fatal(v)
		}
	}
}

func TestScopeCombinations(t *testing.T) {
	scopes := []Scope[Code]{{}, AllowAll[Code](), DenyAll[Code]()}
	for _, mode := range []Mode{Include, Exclude} {
		for _, keys := range [][]Code{{"dock"}, {"yard"}, {"dock", "hill"}} {
			s, err := NewScope(mode, keys)
			if err != nil {
				t.Fatal(err)
			}
			scopes = append(scopes, s)
		}
	}
	for _, a := range scopes {
		for _, b := range scopes {
			got := a.Intersect(b)
			if _, err := json.Marshal(got); err != nil {
				t.Fatal(err)
			}
			for _, k := range []Code{"dock", "yard", "hill", "new", ""} {
				if got.Allows(k) != (a.Allows(k) && b.Allows(k)) {
					t.Fatalf("%v intersect %v: %q", a, b, k)
				}
			}
		}
	}
}
