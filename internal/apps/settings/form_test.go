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

package settings

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"gorm.io/gorm"
)

type selectionSettings struct {
	Home   string   `json:"home" label:"默认地图" source:"test_venue"`
	Maps   []string `json:"maps" label:"地图" source:"test_venue" binding:"max=3"`
	Modes  []string `json:"modes" label:"玩法" options:"pve:人机,ranked:排位" binding:"required"`
	Levels []int    `json:"levels" label:"等级" options:"1:普通,2:稀有"`
}

func TestSettingResourceFields(t *testing.T) {
	old := options.Default
	options.Default = options.Registry{}
	t.Cleanup(func() { options.Default = old })
	calls := 0
	options.Register(&options.Default, "test_venue", options.Source[options.Code]{List: func(*gorm.DB) ([]options.Choice, error) {
		calls++
		return []options.Choice{{Value: "dock", Label: "码头"}, {Value: "hill", Label: "山丘", Disabled: true}, {Value: "yard", Label: "货场"}}, nil
	}})
	g := newGroup(Group[selectionSettings]{Key: "selection", Defaults: func() *selectionSettings {
		return &selectionSettings{Home: "dock", Modes: []string{"pve"}}
	}})
	cur := g.defaults().(*selectionSettings)
	view := g.view(&Setting{}, cur, nil)
	if calls != 0 || view.Fields[0].Input != "select" || view.Fields[1].Source != "test_venue" || view.Fields[1].Type != "string_list" || view.Fields[1].Input != "multiselect" || len(view.Fields[1].Options) != 0 || !reflect.DeepEqual(view.Value["maps"], []string{}) {
		t.Fatalf("unexpected view: %+v", view)
	}
	next, err := g.merge(nil, cur, nil, json.RawMessage(`{"maps":["yard","dock"],"levels":[2,1]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := &selectionSettings{Home: "dock", Maps: []string{"yard", "dock"}, Modes: []string{"pve"}, Levels: []int{2, 1}}
	if calls != 1 || !reflect.DeepEqual(next, want) || cur.Maps != nil || len(g.diff(cur, nil, next)) != 2 {
		t.Fatalf("unexpected merge: %+v", next)
	}
	stored, err := g.encode(next)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _ := g.decode(context.Background(), &Setting{Key: g.key, Value: stored})
	if !reflect.DeepEqual(decoded, want) {
		t.Fatal(stored)
	}
	cleared, err := g.merge(nil, next, nil, json.RawMessage(`{"home":"","maps":[]}`), nil)
	if err != nil || cleared.(*selectionSettings).Home != "" || !reflect.DeepEqual(cleared.(*selectionSettings).Maps, []string{}) {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	for _, raw := range []string{
		`{"maps":"dock,yard"}`, `{"maps":null}`, `{"maps":[null]}`, `{"maps":[1]}`,
		`{"maps":["dock","dock"]}`, `{"maps":["hill"]}`, `{"maps":["missing"]}`, `{"home":"hill"}`,
		`{"modes":[]}`, `{"modes":["other"]}`, `{"levels":[2,2]}`, `{"levels":[3]}`, `{"unknown":true}`,
	} {
		if _, err := g.merge(nil, next, nil, json.RawMessage(raw), nil); fault.KindOf(err) != fault.KindInvalid {
			t.Fatalf("expected invalid: %s: %v", raw, err)
		}
	}
	if !reflect.DeepEqual(next, want) {
		t.Fatal("invalid submission changed saved values")
	}
}

func TestSettingScopes(t *testing.T) {
	registerTestVenues(t)
	options.Register(&options.Default, "item", options.Source[options.ID]{List: func(*gorm.DB) ([]options.Option[options.ID], error) {
		return []options.Option[options.ID]{{Value: ^options.ID(0), Label: "道具"}}, nil
	}})
	type testGroup struct {
		Venues options.Scope[options.Code] `json:"venues" source:"venue"`
		Items  options.Scope[options.ID]   `json:"items" source:"item"`
	}
	g := newGroup(Group[testGroup]{Key: "test", Defaults: func() *testGroup {
		return &testGroup{Venues: options.AllowAll[options.Code](), Items: options.DenyAll[options.ID]()}
	}})
	cur := g.defaults().(*testGroup)
	if g.fields[0].Input != "scope" || g.fields[1].Type != "scope" {
		t.Fatal(g.fields)
	}
	next, err := g.merge(nil, cur, nil, json.RawMessage(`{"venues":{"mode":"exclude","values":["dock"]},"items":{"mode":"include","values":["18446744073709551615"]}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := g.encode(next)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _ := g.decode(context.Background(), &Setting{Key: g.key, Value: stored})
	if !reflect.DeepEqual(decoded, next) || len(g.diff(cur, nil, next)) != 2 || !cur.Venues.Allows("dock") {
		t.Fatal(stored)
	}
	for _, raw := range []string{
		`{"venues":"dock"}`, `{"venues":["dock"]}`, `{"venues":{"mode":"include","values":[]}}`,
		`{"venues":{"mode":"exclude","values":["closed"]}}`, `{"venues":{"mode":"include","values":["unknown"]}}`,
		`{"items":{"mode":"include","values":[1]}}`, `{"items":{"mode":"exclude","values":["1"]}}`,
	} {
		if _, err := g.merge(nil, cur, nil, json.RawMessage(raw), nil); fault.KindOf(err) != fault.KindInvalid {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{`{}`, `{"venues":"dock"}`} {
		value, _ := g.decode(context.Background(), &Setting{Key: g.key, Value: raw})
		if value.(*testGroup).Venues.Mode() != options.None {
			t.Fatal("invalid stored scope granted access")
		}
	}
}

func registerTestVenues(t *testing.T) {
	t.Helper()
	old := options.Default
	options.Default = options.Registry{}
	t.Cleanup(func() { options.Default = old })
	options.Register(&options.Default, "venue", options.Source[options.Code]{List: func(*gorm.DB) ([]options.Choice, error) {
		return []options.Choice{{Value: "dock", Label: "码头"}, {Value: "closed", Label: "停用", Disabled: true}}, nil
	}})
}

func TestAgentAutomationSettings(t *testing.T) {
	registerTestVenues(t)
	g := Agent.g
	cur := g.defaults()
	view := g.view(&Setting{}, cur, nil)
	for _, key := range []string{"checkin", "claim_mail", "claim_missions", "buy_shop", "sell_collectibles"} {
		if view.Value[key] != false {
			t.Fatalf("%s must default to off", key)
		}
	}
	next, err := g.merge(nil, cur, nil, json.RawMessage(`{"checkin":true,"claim_mail":true,"claim_missions":true,"buy_shop":true,"sell_collectibles":true}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := next.(*AgentSettings)
	if !cfg.Checkin || !cfg.ClaimMail || !cfg.ClaimMissions || !cfg.BuyShop || !cfg.SellCollectibles || len(g.diff(cur, nil, next)) != 5 {
		t.Fatal(cfg)
	}
}
