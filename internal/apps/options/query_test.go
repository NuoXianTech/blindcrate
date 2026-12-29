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
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"gorm.io/gorm"
)

func TestSearchAndResolve(t *testing.T) {
	var r Registry
	loads := 0
	Register(&r, "venue", Source[Code]{Namespace: "test_options_venue", List: func(*gorm.DB) ([]Choice, error) {
		loads++
		return []Choice{
			{Value: "dock", Label: "码头仓库"},
			{Value: "hidden", Label: "秘密仓库", Disabled: true},
			{Value: "yard", Label: "货场", Hint: "南仓库"},
			{Value: "hill", Label: "山丘"},
		}, nil
	}})
	tx := &gorm.DB{}
	all := func(Choice) bool { return true }
	player := func(c Choice) bool { return !c.Disabled && c.Value != "hill" }
	check := func(q Query, filter func(Choice) bool, want, cursor string) {
		t.Helper()
		page, err := r.Query(tx, "venue", q, filter)
		var got []string
		for _, item := range page.Items {
			got = append(got, string(item.Value))
		}
		if err != nil || page.Items == nil || strings.Join(got, ",") != want || page.NextCursor != cursor {
			t.Fatalf("%+v: %+v %v", q, page, err)
		}
		if len(page.Items) > 0 {
			page.Items[0].Value = "overwritten"
		}
	}
	check(Query{}, all, "dock,hidden,yard,hill", "")
	check(Query{Search: " 仓库 ", Limit: 1}, player, "dock", "dock")
	check(Query{Search: "仓库", Cursor: "dock", Limit: 1}, player, "yard", "")
	check(Query{Search: "DOCK"}, player, "dock", "")
	check(Query{Values: []Code{"yard", "hidden", "missing", "hill", "dock"}}, player, "yard,dock", "")
	check(Query{Search: "秘密"}, player, "", "")
	check(Query{Values: []Code{"hidden"}}, all, "hidden", "")
	if loads != 1 {
		t.Fatal(loads)
	}
	r.sources["venue"].snapshot.InvalidateLocal()
	check(Query{Limit: 2}, player, "dock,yard", "")
	if loads != 2 {
		t.Fatal(loads)
	}
	for _, q := range []Query{{Cursor: "hidden"}, {Cursor: "missing"}, {Cursor: "yard", Search: "码头"}} {
		if _, err := r.Query(tx, "venue", q, player); fault.KindOf(err) != fault.KindInvalid {
			t.Fatalf("%+v: %v", q, err)
		}
	}
}

func TestInvalidQueryBeforeLoad(t *testing.T) {
	var r Registry
	Register(&r, "item", Source[ID]{List: func(*gorm.DB) ([]Option[ID], error) { t.Fatal("invalid query hit database"); return nil, nil }})
	all := func(Choice) bool { return true }
	for _, q := range []Query{
		{Limit: -1}, {Limit: 101}, {Search: strings.Repeat("字", 129)}, {Cursor: "01"},
		{Values: []Code{}}, {Values: make([]Code, 257)}, {Values: []Code{"01"}}, {Values: []Code{"0"}},
		{Values: []Code{"18446744073709551616"}}, {Values: []Code{"1", "1"}}, {Values: []Code{"1"}, Limit: 1},
		{Values: []Code{"1"}, Search: "a"}, {Values: []Code{"1"}, Cursor: "1"},
	} {
		if _, err := r.Query(nil, "item", q, all); fault.KindOf(err) != fault.KindInvalid {
			t.Fatalf("%+v: %v", q, err)
		}
	}
	if _, err := r.Query(nil, "missing", Query{}, all); fault.KindOf(err) != fault.KindNotFound {
		t.Fatal(err)
	}
}
