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

package optionsapi

import (
	"fmt"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"gorm.io/gorm"
)

func TestHistoryAndAgentOptions(t *testing.T) {
	var r options.Registry
	options.Register(&r, "venue", options.Source[options.Code]{List: func(*gorm.DB) ([]options.Choice, error) {
		var rows []options.Choice
		for i := 1; i <= 102; i++ {
			rows = append(rows, options.Choice{Value: options.Code(fmt.Sprintf("v%d", i)), Label: fmt.Sprintf("地图%d", i), Disabled: i == 102})
		}
		return rows, nil
	}})
	tx := &gorm.DB{}
	page, err := r.Query(tx, "venue", options.Query{Limit: 100}, historyVenue)
	if err != nil || len(page.Items) != 100 || page.NextCursor != "v100" {
		t.Fatalf("first page: %d %q %v", len(page.Items), page.NextCursor, err)
	}
	page, err = r.Query(tx, "venue", options.Query{Cursor: options.Code(page.NextCursor)}, historyVenue)
	if err != nil || len(page.Items) != 1 || page.Items[0].Value != "v101" {
		t.Fatalf("second page: %+v %v", page, err)
	}
	scope, err := options.NewScope(options.Include, []options.Code{"v1", "v102"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &settings.AgentSettings{Enabled: true, Venues: scope}
	for _, q := range []options.Query{{Search: "地图"}, {Values: []options.Code{"v1", "v101", "v102"}}} {
		page, err = r.Query(tx, "venue", q, agentFilter(cfg, "venue"))
		if err != nil || len(page.Items) != 1 || page.Items[0].Value != "v1" {
			t.Fatalf("agent: %+v %v", page, err)
		}
	}
	enabled := options.Choice{Value: "v101"}
	if !historyVenue(enabled) || agentFilter(cfg, "item")(enabled) {
		t.Fatal("unexpected player resource visibility")
	}
	for _, source := range []string{"currency", "match_item"} {
		if !agentFilter(cfg, source)(enabled) || agentFilter(cfg, source)(options.Choice{Disabled: true}) {
			t.Fatal(source)
		}
	}
	cfg.Enabled = false
	for _, source := range []string{"currency", "match_item", "venue"} {
		if agentFilter(cfg, source)(options.Choice{Value: "v1"}) {
			t.Fatal(source)
		}
	}
}
