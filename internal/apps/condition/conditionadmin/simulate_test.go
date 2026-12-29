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

package conditionadmin

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	_ "github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/gin-gonic/gin"
)

func TestSimulationRequest(t *testing.T) {
	const leaf = `{"fact":"account.age_days","operator":"gte","value":30}`
	req := SimulationRequest{Scene: condition.Entry, Expression: []byte(leaf), Values: map[string]json.RawMessage{"": []byte("12")}}
	report, err := req.evaluate(nil)
	if err != nil || report.Result.Met || report.Result.Current != engine.IntValue(12) {
		t.Fatalf("report %+v error %v", report, err)
	}
	for _, invalid := range []SimulationRequest{
		{Scene: condition.Entry, Expression: []byte(leaf)},
		{Scene: condition.Entry, Expression: []byte(leaf), Values: req.Values, UserID: "1"},
		{Scene: condition.Entry, Expression: []byte(leaf), UserID: "0"},
		{Scene: condition.Entry, Expression: []byte("[]"), Values: req.Values},
		{Scene: condition.Entry, Expression: []byte(leaf), Values: map[string]json.RawMessage{}},
	} {
		if _, err := invalid.evaluate(nil); fault.KindOf(err) != fault.KindInvalid {
			t.Errorf("expected validation error, got %v", err)
		}
	}
}

func TestPlayerSimulationSQL(t *testing.T) {
	if !db.Ready() {
		t.Skip("PostgreSQL disabled")
	}
	tx := db.DB(t.Context()).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	for _, query := range []string{
		"SET LOCAL search_path = pg_temp, pg_catalog",
		"CREATE TEMP TABLE users(id bigint PRIMARY KEY)",
		"CREATE TEMP TABLE venues(id bigint, code text, bid_currency text, deleted_at timestamptz)",
		"CREATE TEMP TABLE stats(user_id bigint, scope text, period text, metric text, value bigint)",
		"INSERT INTO users VALUES(42),(43)",
		"INSERT INTO venues VALUES(1,'dock','chip',null)",
		"INSERT INTO stats VALUES (42,'venue:dock','total','matches',12),(42,'venue:dock','total','wins',5),(42,'venue:pier','total','wins',99),(43,'venue:dock','total','wins',99)",
	} {
		if err := tx.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	const rule = `{"op":"and","children":[
 {"fact":"stats.matches","params":{"venue":"dock"},"operator":"gte","value":10},
 {"fact":"stats.wins","params":{"venue":"dock"},"operator":"gte","value":6}]}`
	for _, scene := range []string{condition.Entry, condition.Purchase, condition.Claim, condition.Receive, condition.Redeem} {
		req := SimulationRequest{Scene: scene, Expression: []byte(rule), UserID: "42"}
		report, err := req.evaluate(tx)
		if err != nil {
			t.Fatal(scene, err)
		}
		root := report.Result
		if root.Met || root.Matched != 1 || root.Children[0].Current != engine.IntValue(12) || root.Children[1].Current != engine.IntValue(5) {
			t.Fatalf("%s: %+v", scene, root)
		}
		req.UserID = "44"
		if _, err := req.evaluate(tx); fault.KindOf(err) != fault.KindNotFound {
			t.Fatalf("unknown player: %v", err)
		}
		req.UserID = ""
		req.Values = map[string]json.RawMessage{"/children/0": []byte("12"), "/children/1": []byte("6")}
		if got, err := req.evaluate(tx); err != nil || !got.Result.Met {
			t.Fatalf("%s manual: %+v %v", scene, got, err)
		}
	}
}

func TestSimulationHTTP(t *testing.T) {
	if !db.Ready() {
		t.Skip("PostgreSQL disabled")
	}
	r := gin.New()
	r.POST("/simulate", Simulate)
	const leaf = `{"fact":"account.age_days","operator":"gte","value":3}`
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"scene":"venue.entry","expression":` + leaf + `,"values":{"":0}}`, 200},
		{`{"scene":"venue.entry","expression":` + leaf + `,"values":{"":0},"user_id":"42"}`, 400},
		{`{"scene":"unknown","expression":` + leaf + `,"values":{"":0}}`, 400},
		{`{"scene":"venue.entry","expression":[],"values":{}}`, 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/simulate", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		if tc.status == 200 {
			var body struct {
				Data struct {
					Result struct {
						Current *int
						Met     *bool
					}
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			result := body.Data.Result
			if result.Current == nil || *result.Current != 0 || result.Met == nil || *result.Met {
				t.Fatal(w.Body.String())
			}
		}
	}
}
