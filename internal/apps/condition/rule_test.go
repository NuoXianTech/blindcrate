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

package condition

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
)

func TestRuleSQL(t *testing.T) {
	if !db.Ready() {
		t.Skip("PostgreSQL disabled")
	}
	tx := db.DB(t.Context()).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	for _, q := range []string{
		"SET LOCAL search_path = pg_temp, pg_catalog",
		"CREATE TEMP TABLE rule_test (id bigint primary key, requirements jsonb not null)",
		"CREATE TEMP TABLE wallet_balances(user_id bigint, currency text,balance bigint)",
		"CREATE TEMP TABLE currencies(code text,deleted_at timestamptz)",
		"INSERT INTO wallet_balances VALUES(42,'chip',10)",
	} {
		if err := tx.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		ID           int64
		Requirements Rule `gorm:"type:jsonb;serializer:json;not null"`
	}
	item := row{ID: 1}
	raw := `{"op":"and","children":[{"op":"or","children":[{"fact":"wallet.available","params":{"currency":"chip"},"operator":"gte","value":10}]}]}`
	if err := json.Unmarshal([]byte(raw), &item.Requirements); err != nil {
		t.Fatal(err)
	}
	var refs PendingReferences
	if err := item.Requirements.Validate(refs.Collect(tx), Purchase); err != nil {
		t.Fatal(err)
	}
	if err := refs.Validate(tx); err == nil {
		t.Fatal("missing currency")
	}
	if err := tx.Exec("INSERT INTO currencies VALUES ('chip',null)").Error; err != nil {
		t.Fatal(err)
	}
	if err := refs.Validate(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Table("rule_test").Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	var stored row
	if err := tx.Table("rule_test").First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"chip", "chi", "gold"} {
		var used bool
		if err := tx.Raw(currencyUsageSQL("rule_test", "requirements"), currencyPath, code).Scan(&used).Error; err != nil || used != (code == "chip") {
			t.Fatal(code, used, err)
		}
	}
	now := time.Now()
	batch, err := Prepare(tx, 42, Purchase, now, []Rule{stored.Requirements})
	if err != nil {
		t.Fatal(err)
	}
	if progress, err := batch.Explain(0); err != nil || !progress.Met {
		t.Fatal(progress, err)
	}
	if err := tx.Exec("UPDATE pg_temp.wallet_balances SET balance=9").Error; err != nil {
		t.Fatal(err)
	}
	decision, err := stored.Requirements.Check(tx, 42, Purchase, now)
	if err != nil || decision.Met || decision.Failure == nil || decision.Failure.Path != "/children/0" {
		t.Fatal(decision, err)
	}
}

func TestRuleRequiresExplicitExpression(t *testing.T) {
	for _, raw := range []string{"[]", "null", `{"version":1,"root":{"op":"and","children":[]}}`} {
		var rule Rule
		if json.Unmarshal([]byte(raw), &rule) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if err := (Rule{}).Validate(nil, Entry); err == nil {
		t.Fatal("accepted missing rule")
	}
	if d, err := Open().Check(nil, 1, Entry, time.Now()); err != nil || !d.Met {
		t.Fatal(d, err)
	}
}
