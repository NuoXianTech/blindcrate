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

package migrator

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/checkin"
	"github.com/NuoXianTech/blindcrate/internal/apps/codex"
	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/leaderboard"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission"
	"github.com/NuoXianTech/blindcrate/internal/apps/pack"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/redeem"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm/schema"
)

func TestInitMigrationEmbeddedAndConsistent(t *testing.T) {
	src, err := iofs.New(migrationFS, "migrations")
	if err != nil {
		t.Fatalf("load embedded migrations failed: %v", err)
	}
	defer src.Close()

	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations dir failed: %v", err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	wantFiles := []string{"000001_init.down.sql", "000001_init.up.sql", "000002_condition_expression.down.sql", "000002_condition_expression.up.sql"}
	if !slices.Equal(names, wantFiles) {
		t.Fatalf("unexpected migration files: got %v, want %v", names, wantFiles)
	}

	// golang-migrate 在事务中执行迁移, 不允许使用 CONCURRENTLY
	for _, name := range names {
		raw, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatalf("read %s failed: %v", name, err)
		}
		if strings.Contains(strings.ToUpper(string(raw)), "CONCURRENTLY") {
			t.Errorf("migration %s must not contain CONCURRENTLY inside a transaction", name)
		}
	}

	upRaw, err := migrationFS.ReadFile("migrations/000001_init.up.sql")
	if err != nil {
		t.Fatalf("read 000001 up failed: %v", err)
	}
	downRaw, err := migrationFS.ReadFile("migrations/000001_init.down.sql")
	if err != nil {
		t.Fatalf("read 000001 down failed: %v", err)
	}
	upSQL, downSQL := string(upRaw), string(downRaw)

	// 检查所有建表与回滚删表一一对应
	createTableRe := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z0-9_]+)`)
	dropTableRe := regexp.MustCompile(`(?i)DROP\s+TABLE\s+IF\s+EXISTS\s+([a-z0-9_]+)`)
	createdTables := make(map[string]bool)
	for _, m := range createTableRe.FindAllStringSubmatch(upSQL, -1) {
		if createdTables[m[1]] {
			t.Errorf("duplicate CREATE TABLE %s in 000001_init.up.sql", m[1])
		}
		createdTables[m[1]] = true
	}
	droppedTables := make(map[string]bool)
	for _, m := range dropTableRe.FindAllStringSubmatch(downSQL, -1) {
		droppedTables[m[1]] = true
	}
	for table := range createdTables {
		if !droppedTables[table] {
			t.Errorf("table %s created in up.sql is missing from down.sql", table)
		}
	}
	for table := range droppedTables {
		if !createdTables[table] {
			t.Errorf("table %s dropped in down.sql was not created in up.sql", table)
		}
	}

	// 检查索引名无重复且包含全部性能索引、不再保留已被覆盖替代的旧索引
	indexes := parseIndexes(t, upSQL)

	requiredPerfIndexes := []string{
		"idx_users_avatar_url_rev",
		"idx_users_username_lower_pattern",
		"idx_users_email_lower_pattern",
		"idx_audit_logs_actor_id_desc",
		"idx_audit_logs_action_id_desc",
		"idx_audit_logs_target_id_desc",
		"idx_wallet_transactions_user_id_desc",
		"idx_items_image_url_rev",
		"idx_inventory_transactions_user_root",
		"idx_inventory_transactions_user_batch",
		"idx_matches_status_created_at",
		"idx_matches_active",
		"idx_stats_board_rank",
		"idx_stats_cleanup_period",
		"idx_ranked_ratings_board_rank",
		"idx_ranked_ratings_season_user",
		"idx_venues_image_url_rev",
		"idx_shop_items_image_url_rev",
		"idx_uploads_active_id",
		"idx_mails_user_active",
		"idx_mission_claims_cleanup_period",
		"idx_checkins_cleanup_period",
	}
	for _, idx := range requiredPerfIndexes {
		if indexes[idx] == "" {
			t.Errorf("expected performance index %s in 000001_init.up.sql", idx)
		}
	}
	for _, obsolete := range []string{
		"idx_stats_board", "idx_ranked_ratings_board",
		"idx_users_last_login_at", "idx_users_created_at", "idx_imports_user_id", "idx_imports_created_at",
		"uniq_auction_bids_match_id_round_seat", "uniq_auction_hints_match_id_round",
	} {
		if indexes[obsolete] != "" {
			t.Errorf("obsolete index %s should be replaced in 000001_init.up.sql", obsolete)
		}
	}
}

func parseIndexes(t *testing.T, sql string) map[string]string {
	t.Helper()
	indexes := make(map[string]string)
	re := regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+(\w+)\s+ON\s+(\w+)`)
	for _, m := range re.FindAllStringSubmatch(sql, -1) {
		if indexes[m[1]] != "" {
			t.Errorf("duplicate index name %s in 000001_init.up.sql", m[1])
		}
		indexes[m[1]] = m[2]
	}
	return indexes
}

var allModels = []any{
	&agent.Token{},
	&auth.User{},
	&auth.UserIdentity{},
	&playersettings.Settings{},
	&audit.Log{},
	&wallet.Currency{},
	&wallet.Balance{},
	&wallet.Transaction{},
	&settings.Setting{},
	&item.Quality{},
	&item.Item{},
	&inventory.UserItem{},
	&inventory.Transaction{},
	&inventory.SellOrder{},
	&inventory.SellOrderItem{},
	&loot.Pool{},
	&loot.Entry{},
	&match.Match{},
	&match.Player{},
	&stats.Stat{},
	&leaderboard.Board{},
	&season.Season{},
	&ranked.Rating{},
	&ranked.Tier{},
	&venue.Venue{},
	&auction.Match{},
	&auction.Lot{},
	&auction.Player{},
	&auction.Bid{},
	&auction.DepotItem{},
	&auction.Use{},
	&auction.HostHint{},
	&auction.HypeEvent{},
	&auction.CarryPreference{},
	&auction.SuspectReview{},
	&shop.Item{},
	&shop.Order{},
	&upload.Upload{},
	&pack.Import{},
	&mailbox.Mail{},
	&mailbox.Broadcast{},
	&mission.Mission{},
	&mission.ClaimRecord{},
	&checkin.Day{},
	&checkin.Record{},
	&codex.Set{},
	&codex.ClaimRecord{},
	&bot.Name{},
	&bot.Persona{},
	&redeem.Batch{},
	&redeem.Code{},
	&redeem.Record{},
	&effect.UseRecord{},
}

func TestModelsMatchInitMigration(t *testing.T) {
	upRaw, err := migrationFS.ReadFile("migrations/000001_init.up.sql")
	if err != nil {
		t.Fatalf("read 000001 up failed: %v", err)
	}
	sqlTables, primaryKeys := parseCreateTableColumns(string(upRaw))
	indexes := parseIndexes(t, string(upRaw))

	cache := &sync.Map{}
	ns := schema.NamingStrategy{}
	modelTables := make(map[string]map[string]bool, len(allModels))

	for _, m := range allModels {
		s, err := schema.Parse(m, cache, ns)
		if err != nil {
			t.Fatalf("parse model %T failed: %v", m, err)
		}
		if !slices.Equal(s.PrimaryFieldDBNames, primaryKeys[s.Table]) {
			t.Errorf("primary key of %s: model %v, SQL %v", s.Table, s.PrimaryFieldDBNames, primaryKeys[s.Table])
		}
		for _, idx := range s.ParseIndexes() {
			if indexes[idx.Name] != s.Table {
				t.Errorf("model %T declares index %q missing from init SQL for %s", m, idx.Name, s.Table)
			}
		}
		cols := make(map[string]bool)
		for _, f := range s.Fields {
			if f.DBName != "" && !f.IgnoreMigration {
				cols[f.DBName] = true
			}
		}
		modelTables[s.Table] = cols

		sqlCols, ok := sqlTables[s.Table]
		if !ok {
			t.Errorf("model %T table %q is missing from 000001_init.up.sql", m, s.Table)
			continue
		}
		for col := range cols {
			if !sqlCols[col] {
				t.Errorf("model %T column %s.%s is missing from 000001_init.up.sql", m, s.Table, col)
			}
		}
		for col := range sqlCols {
			if !cols[col] {
				t.Errorf("SQL column %s.%s has no matching field in model %T", s.Table, col, m)
			}
		}
	}

	for table := range sqlTables {
		if _, ok := modelTables[table]; !ok {
			t.Errorf("SQL table %q in 000001_init.up.sql is missing from allModels", table)
		}
	}
}

func parseCreateTableColumns(sql string) (map[string]map[string]bool, map[string][]string) {
	primaryKeys := make(map[string][]string)
	// 先去掉行注释, 避免注释中的括号或逗号干扰解析
	lines := strings.Split(sql, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "--"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	clean := strings.Join(lines, "\n")

	re := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z0-9_]+)\s*\(`)
	tables := make(map[string]map[string]bool)
	matches := re.FindAllStringSubmatchIndex(clean, -1)

	for _, m := range matches {
		name := strings.ToLower(clean[m[2]:m[3]])
		bodyStart := m[1]
		depth := 1
		bodyEnd := -1
		for i := bodyStart; i < len(clean); i++ {
			switch clean[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					bodyEnd = i
				}
			}
			if bodyEnd >= 0 {
				break
			}
		}
		if bodyEnd < 0 {
			continue
		}

		cols := make(map[string]bool)
		for _, item := range splitTopLevelCSV(clean[bodyStart:bodyEnd]) {
			fields := strings.Fields(item)
			if len(fields) == 0 {
				continue
			}
			first := strings.ToLower(strings.Trim(fields[0], `"`))
			switch first {
			case "primary":
				for _, key := range strings.Split(item[strings.IndexByte(item, '(')+1:strings.LastIndexByte(item, ')')], ",") {
					primaryKeys[name] = append(primaryKeys[name], strings.TrimSpace(key))
				}
				continue
			case "constraint", "unique", "check", "foreign", "exclude":
				continue
			}
			if strings.Contains(strings.ToUpper(item), "PRIMARY KEY") {
				primaryKeys[name] = []string{first}
			}
			cols[first] = true
		}
		tables[name] = cols
	}
	return tables, primaryKeys
}

func splitTopLevelCSV(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

func TestConditionMigration(t *testing.T) {
	if !db.Ready() {
		t.Skip("PostgreSQL disabled")
	}
	ctx := t.Context()
	pool, err := db.DB(ctx).DB()
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string) {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec("SET LOCAL search_path = pg_temp, pg_catalog")
	tables := []string{"venues", "shop_items", "missions", "mail_broadcasts", "redeem_batches"}
	for _, table := range tables {
		exec("CREATE TEMP TABLE " + table + " (id bigint, requirements jsonb NOT NULL)")
	}
	exec("INSERT INTO missions VALUES (12, '[]')")
	if err := checkExpressions(ctx, tx); err == nil || !strings.Contains(err.Error(), "missions id=12") {
		t.Fatalf("preflight: %v", err)
	}
	exec("DELETE FROM pg_temp.missions WHERE id=12")
	run := func(direction string) {
		sql, err := migrationFS.ReadFile("migrations/000002_condition_expression." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range strings.Split(string(sql), ";") {
			if strings.TrimSpace(stmt) != "" {
				exec(stmt)
			}
		}
	}
	run("up")
	for _, table := range tables {
		exec("INSERT INTO " + table + "(id) VALUES(1)")
	}
	if err := checkExpressions(ctx, tx); err != nil {
		t.Fatal(err)
	}
	run("down")
	run("up")
}
