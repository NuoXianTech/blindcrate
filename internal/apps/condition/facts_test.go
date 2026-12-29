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

package condition_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	_ "github.com/NuoXianTech/blindcrate/internal/apps/auction"
	_ "github.com/NuoXianTech/blindcrate/internal/apps/checkin"
	_ "github.com/NuoXianTech/blindcrate/internal/apps/codex"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	_ "github.com/NuoXianTech/blindcrate/internal/apps/mission"
	_ "github.com/NuoXianTech/blindcrate/internal/apps/shop"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
	"gorm.io/gorm"
)

func planFor(t *testing.T, raw string) *engine.Plan {
	t.Helper()
	expr, err := engine.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	p, err := condition.Facts.Compile(expr, "venue.entry")
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return p
}

func rule(fact, params, value string) string {
	return fmt.Sprintf(`{"fact":%q,"params":%s,"operator":"eq","value":%s}`, fact, params, value)
}

func TestStatDimensions(t *testing.T) {
	for _, tc := range []struct{ params, scope, period string }{
		{`{}`, "all", "total"},
		{`{"mode":"pve"}`, "mode:pve", "total"},
		{`{"venue":"dock","period":"day"}`, "venue:dock", "day"},
		{`{"venue":"dock","mode":"ranked","period":"week"}`, "venue:dock:ranked", "week"},
		{`{"venue":"dock","mode":"pve","period":"season"}`, "venue:dock:pve", "season"},
	} {
		for _, metric := range []string{"matches", "wins", "bid_won", "item_used"} {
			p := planFor(t, rule("stats."+metric, tc.params, "1"))
			deps := p.Dependencies()
			if len(deps) != 1 || deps[0] != condition.StatDependency(metric, tc.scope, tc.period) {
				t.Fatal(metric, tc, deps)
			}
		}
	}
	for _, raw := range []string{
		rule("venue.matches", `{}`, "1"),
		rule("venue.wins", `{"venue":""}`, "1"),
		rule("venue.matches", `{"venue":"dock:ranked"}`, "1"),
		rule("stats.wins", `{"mode":"free"}`, "1"),
		rule("stats.matches", `{"venue":"dock:ranked"}`, "1"),
		rule("stats.matches", `{"period":"never"}`, "1"),
		rule("stats.profit", `{}`, "1"),
		rule("ranked.afk", `{"mode":"pve"}`, "1"),
		rule("checkin.days", `{"venue":"dock"}`, "1"),
		rule("shop.purchases", `{"product":"pass","venue":"dock"}`, "1"),
		rule("time.window", `{"from":"22:00"}`, "true"),
	} {
		expr, err := engine.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := condition.Facts.Compile(expr, "venue.entry"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestBusinessSimulation(t *testing.T) {
	now := time.Date(2026, 11, 24, 1, 0, 0, 0, schedule.Location)
	data := engine.Snapshot{
		{Source: "season.current"}:                                    engine.Sample("s1"),
		{Source: "ranked.rating"}:                                     engine.Sample(int64(1300)),
		{Source: "ranked.banned"}:                                     engine.Sample(false),
		{Source: "match.active"}:                                      engine.Sample(false),
		condition.StatDependency("afk", "venue:dock:ranked", "total"): engine.Sample(int64(2)),
	}
	s := engine.NewSimulation(now, data)
	for _, raw := range []string{
		rule("time.window", `{"weekdays":[1],"from":"22:00","to":"02:00"}`, "true"),
		rule("time.weekday", `{}`, `"周二"`),
		rule("season.active", `{"season":"*"}`, "true"),
		rule("season.active", `{"season":"s2"}`, "false"),
		rule("season.current", `{}`, `"s1"`),
		rule("ranked.rating", `{}`, "1300"),
		rule("ranked.banned", `{}`, "false"),
		rule("ranked.afk", `{"venue":"dock"}`, "2"),
		rule("match.active", `{}`, "false"),
	} {
		if d, err := s.Check(planFor(t, raw)); err != nil || !d.Met {
			t.Errorf("%s: %+v %v", raw, d, err)
		}
	}
}

// 仅在事务私有的 PostgreSQL 临时表中测试。屏蔽业务 schema，避免缺表时读取真实数据。
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	if !db.Ready() {
		t.Skip("PostgreSQL disabled")
	}
	tx := db.DB(t.Context()).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	if err := tx.Exec("SET LOCAL search_path = pg_temp, pg_catalog").Error; err != nil {
		t.Fatal(err)
	}
	return tx
}

func fixture(t *testing.T, tx *gorm.DB, sql string) {
	t.Helper()
	for _, query := range strings.Split(sql, ";") {
		if strings.TrimSpace(query) != "" {
			if err := tx.Exec(query).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBusinessStatsSQL(t *testing.T) {
	tx := testDB(t)
	fixture(t, tx, `
 CREATE TEMP TABLE stats(user_id bigint, scope text, period text, metric text, value bigint);
 CREATE TEMP TABLE venues(id bigint, code text, bid_currency text, deleted_at timestamptz);
 CREATE TEMP TABLE currencies(code text, deleted_at timestamptz);
 CREATE TEMP TABLE shop_items(code text, deleted_at timestamptz);
 CREATE TEMP TABLE missions(code text, cycle text, scope text, metric text, target bigint, is_enabled boolean, deleted_at timestamptz);
 INSERT INTO venues VALUES(1,'dock','chip',null),(2,'pier','chip',null);
 INSERT INTO currencies VALUES ('chip',null),('gold',null);
 INSERT INTO shop_items VALUES ('pass',null);
 INSERT INTO missions VALUES ('first','once','venue:dock','wins',1,true,null);
 INSERT INTO stats VALUES
 (42,'venue:dock','total','matches',12),(42,'venue:dock','total','wins',5),
 (42,'venue:dock:ranked','week:2026-W48','wins',3),
 (42,'venue:dock:pve','week:2026-W48','wins',7),
 (42,'venue:pier:ranked','week:2026-W48','wins',8),
 (42,'venue:dock','total','profit:chip',-30),
 (42,'all','total','checkins',7),(42,'all','total','shop_buy:pass',2),
 (43,'venue:dock','total','matches',99)`)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, schedule.Location)
	req := engine.Request{Tx: tx, UserID: 42, Now: now}
	dock := `{"venue":"dock"}`
	rules := []string{
		rule("stats.matches", dock, "12"), rule("stats.wins", dock, "5"), rule("stats.win_rate", dock, "4166"),
		rule("venue.matches", dock, "12"), rule("venue.wins", dock, "5"),
		rule("venue.wins", `{"venue":"dock","mode":"ranked","period":"week"}`, "3"),
		rule("venue.matches", `{"venue":"pier"}`, "0"),
		rule("stats.wins", `{"venue":"dock","mode":"ranked","period":"week"}`, "3"),
		rule("stats.profit", `{"venue":"dock","currency":"chip"}`, "-30"),
		rule("stats.matches", `{"venue":"pier"}`, "0"),
		rule("stats.win_rate", `{"venue":"pier"}`, "0"),
		rule("checkin.days", `{}`, "7"),
		rule("shop.purchases", `{"product":"pass"}`, "2"),
		rule("mission.completed", `{"mission":"first"}`, "true"),
	}
	plan := planFor(t, `{"op":"and","children":[`+strings.Join(rules, ",")+"]}")
	if err := plan.ValidateReferences(tx); err != nil {
		t.Fatal(err)
	}
	if d, err := condition.Providers.NewSession(req).Check(plan); err != nil || !d.Met {
		t.Fatalf("check: %+v %v", d.Failure, err)
	}
	full, err := condition.Providers.NewSession(req).ExplainAll(plan, plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range full {
		for i, v := range root.Children {
			if !v.Met {
				t.Errorf("%s: %v", rules[i], v.Current)
			}
		}
	}
	for _, raw := range []string{rule("stats.wins", `{"venue":"absent"}`, "0"), rule("stats.profit", `{"venue":"dock","currency":"gold"}`, "0")} {
		var problem *engine.Problem
		if err := planFor(t, raw).ValidateReferences(tx); !errors.As(err, &problem) || problem.Code != "invalid_reference" {
			t.Fatal(raw, err)
		}
	}
}

func TestBusinessCatalogSQL(t *testing.T) {
	tx := testDB(t)
	fixture(t, tx, `
	CREATE TEMP TABLE venues(id bigint, code text, name text, sort_order int, deleted_at timestamptz);
	CREATE TEMP TABLE currencies(code text, name text, is_enabled boolean, sort_order int, deleted_at timestamptz);
	CREATE TEMP TABLE items(id bigint, name text, quality int, is_enabled boolean, deleted_at timestamptz);
	CREATE TEMP TABLE missions(id bigint, code text, name text, is_enabled boolean, sort_order int, deleted_at timestamptz);
	CREATE TEMP TABLE codex_sets(id bigint, code text, name text, is_enabled boolean, sort_order int, deleted_at timestamptz);
	CREATE TEMP TABLE shop_items(id bigint, code text, name text, deleted_at timestamptz);
	CREATE TEMP TABLE seasons(id bigint, starts_at timestamptz, ends_at timestamptz, deleted_at timestamptz);
	INSERT INTO venues VALUES(1,'dock','码头仓库',1,null)`)
	catalog, err := condition.Facts.Catalog(tx, "venue.entry")
	if err != nil {
		t.Fatal(err)
	}
	byKey := make(map[string]engine.Metadata)
	for _, fact := range catalog {
		byKey[fact.Key] = fact
	}
	for _, key := range []string{"venue.matches", "venue.wins", "stats.matches", "stats.wins", "stats.win_rate", "stats.profit", "stats.bid_won", "stats.item_used"} {
		fields := byKey[key].Fields
		if strings.HasPrefix(key, "venue.") && (len(fields) == 0 || !fields[0].Required) {
			t.Errorf("%s: 地图应为必填项", key)
		}
		if len(fields) < 3 || fields[0].Key != "venue" || len(fields[0].Options) != 1 || fields[0].Options[0].Label != "码头仓库" ||
			fields[1].Key != "mode" || len(fields[1].Options) != 2 || fields[2].Key != "period" || fields[2].Default != "total" {
			t.Errorf("%s: %+v", key, fields)
		}
	}
	t.Logf("registered facts: %d", len(catalog))
}

func TestBusinessAssetsSQL(t *testing.T) {
	tx := testDB(t)
	fixture(t, tx, `
	CREATE TEMP TABLE users(id bigint, created_at timestamptz, email_verified_at timestamptz);
	CREATE TEMP TABLE wallet_balances(user_id bigint, currency text, balance bigint, frozen bigint);
	CREATE TEMP TABLE inventory_items(user_id bigint, item_id bigint, quantity bigint);
	CREATE TEMP TABLE items(id bigint, category text, is_enabled boolean, deleted_at timestamptz);
	CREATE TEMP TABLE codex_sets(code text, item_ids jsonb, is_enabled boolean, deleted_at timestamptz);
	INSERT INTO users VALUES(42,'2026-01-01 12:00:00+00',now());
	INSERT INTO wallet_balances VALUES(42,'chip',100,30),(43,'chip',999,0);
	INSERT INTO inventory_items VALUES(42,1,0),(42,2,7),(43,3,1);
	INSERT INTO items VALUES(1,'collectible',true,null),(2,'collectible',false,null),(3,'collectible',true,null);
	INSERT INTO codex_sets VALUES('done','[1,2]',true,null),('missing','[1,3]',true,null),
	('disabled','[1]',false,null),('empty','[2]',true,null)`)
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	s := condition.Providers.NewSession(engine.Request{Tx: tx, UserID: 42, Now: now})
	rules := []string{
		rule("account.age_days", `{}`, "7"),
		rule("account.email_verified", `{}`, "true"),
		rule("wallet.available", `{"currency":"chip"}`, "100"),
		rule("wallet.available", `{"currency":"gold"}`, "0"),
		rule("inventory.quantity", `{"item_id":1}`, "0"),
		rule("inventory.quantity", `{"item_id":2}`, "7"),
		rule("codex.collected", `{"item_id":1}`, "true"),
		rule("codex.collected", `{"item_id":3}`, "false"),
		rule("codex.count", `{}`, "1"),
		rule("codex.completed", `{"set":"done"}`, "true"),
		rule("codex.completed", `{"set":"missing"}`, "false"),
		rule("codex.completed", `{"set":"disabled"}`, "false"),
		rule("codex.completed", `{"set":"empty"}`, "false"),
	}
	result, err := s.Explain(planFor(t, `{"op":"and","children":[`+strings.Join(rules, ",")+"]}"))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range result.Children {
		if !v.Met {
			t.Errorf("%s: %v", rules[i], v.Current)
		}
	}
}

func TestBusinessStreakSQL(t *testing.T) {
	tx := testDB(t)
	fixture(t, tx, `
	CREATE TEMP TABLE matches(id bigint,status text);
	CREATE TEMP TABLE match_players(match_id bigint,seat int,user_id bigint,rank int);
	CREATE TEMP TABLE auction_players(match_id bigint,seat int,is_practice boolean);
	INSERT INTO matches SELECT i,CASE WHEN i=5 THEN 'cancelled' ELSE 'finished' END FROM generate_series(1,6) i;
	INSERT INTO match_players SELECT i,1,42,CASE WHEN i IN (2,4,5) THEN 2 ELSE 1 END FROM generate_series(1,6) i;
	INSERT INTO auction_players SELECT i,1,i=4 FROM generate_series(1,6) i`)
	s := condition.Providers.NewSession(engine.Request{Tx: tx, UserID: 42})
	result, err := s.Explain(planFor(t, rule("stats.win_streak", `{}`, "2")))
	if err != nil || !result.Met {
		t.Fatal(result, err)
	}
}
