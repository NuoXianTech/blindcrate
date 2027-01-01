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
	"errors"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRegistryLoadsTypedOptions(t *testing.T) {
	var r Registry
	rows := []Option[ID]{
		{Value: 1, Label: "下架物品", Disabled: true},
		{Value: ^ID(0), Label: "钥匙", Hint: "宝箱", Image: "key.webp", Quality: 3},
	}
	tx := &gorm.DB{}
	Register(&r, "item", Source[ID]{First: true, List: func(got *gorm.DB) ([]Option[ID], error) {
		if got != tx {
			t.Fatal("lost transaction")
		}
		return rows, nil
	}})
	const maxID = "18446744073709551615"
	c, err := r.Load(tx, "item")
	if err != nil || c.Default != maxID || len(c.Items) != 2 || !c.Items[0].Disabled || c.Items[1] != (Choice{Value: maxID, Label: "钥匙", Hint: "宝箱", Image: "key.webp", Quality: 3}) {
		t.Fatal(c, err)
	}
	c.Items[1].Label = "changed"
	if rows[1].Label != "钥匙" {
		t.Fatal("source mutated")
	}
	rows[1].Disabled = true
	next, err := r.Load(tx, "item")
	if err != nil || next.Default != "" {
		t.Fatal(next, err)
	}
}

func TestRegistryRejectsInvalidSources(t *testing.T) {
	var r Registry
	list := func(*gorm.DB) ([]Choice, error) { return nil, nil }
	Register(&r, "venue", Source[Code]{List: list})
	for _, tc := range []struct {
		name   string
		source Source[Code]
	}{
		{"venue", Source[Code]{List: list}},
		{"bad name", Source[Code]{List: list}},
		{"empty", Source[Code]{}},
		{"column", Source[Code]{List: list, KeyColumn: "code OR true"}},
		{"conflict", Source[Code]{List: list, First: true, Default: "dock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("registration should fail")
				}
			}()
			Register(&r, tc.name, tc.source)
		})
	}
}

func TestRegistryRejectsBrokenCatalogs(t *testing.T) {
	var r Registry
	if _, err := r.Load(nil, "missing"); err == nil {
		t.Fatal("unknown source")
	}
	var rows []Choice
	var failure error
	Register(&r, "venue", Source[Code]{List: func(*gorm.DB) ([]Choice, error) { return rows, failure }})
	for _, bad := range [][]Choice{
		{{Label: "无代码"}},
		{{Value: "dock", Label: " "}},
		{{Value: "dock", Label: "码头"}, {Value: "dock", Label: "重复"}},
	} {
		rows = bad
		if c, err := r.Load(nil, "venue"); err == nil || len(c.Items) != 0 {
			t.Fatal(c, err)
		}
	}
	failure = errors.New("unavailable")
	if _, err := r.Load(nil, "venue"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestValidateScopeSource(t *testing.T) {
	var r Registry
	Register(&r, "item", Source[ID]{List: func(*gorm.DB) ([]Option[ID], error) {
		t.Fatal("unexpected catalog lookup")
		return nil, nil
	}})
	if err := AllowAll[ID]().Validate(&r, nil, "item"); err != nil {
		t.Fatal(err)
	}
	if err := DenyAll[Code]().Validate(&r, nil, "item"); err == nil {
		t.Fatal("accepted mismatched key type")
	}
	if err := AllowAll[ID]().Validate(&r, nil, "unknown"); err == nil {
		t.Fatal("accepted unknown source")
	}
	var empty Scope[ID]
	if err := empty.Validate(&r, nil, "item"); err == nil {
		t.Fatal("accepted missing scope")
	}
	ids := make([]ID, MaxScopeValues+1)
	for i := range ids {
		ids[i] = ID(i + 1)
	}
	large, err := NewScope(Exclude, ids)
	if err != nil {
		t.Fatal(err)
	}
	if err := large.Validate(&r, nil, "item"); err == nil {
		t.Fatal("accepted oversized scope")
	}
}

func TestScopeValidationRestrictsQuery(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=localhost"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	var r Registry
	Register(&r, "venue", Source[Code]{KeyColumn: "code", List: func(q *gorm.DB) ([]Choice, error) {
		stmt := q.Table("venues").Find(&[]struct{ Code string }{}).Statement
		if !strings.Contains(stmt.SQL.String(), "code IN ($1,$2)") || len(stmt.Vars) != 2 || stmt.Vars[0] != Code("dock") || stmt.Vars[1] != Code("yard") {
			t.Fatalf("expected only selected codes, got %s %v", stmt.SQL.String(), stmt.Vars)
		}
		return []Choice{{Value: "dock", Label: "码头"}}, nil
	}})
	s, err := NewScope(Exclude, []Code{"dock", "yard"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(&r, tx, "venue"); err == nil {
		t.Fatal("missing venue accepted")
	}
}
