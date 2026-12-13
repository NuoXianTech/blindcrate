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
	"testing"

	"github.com/golang-migrate/migrate/v4/source/iofs"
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
	wantFiles := []string{"000001_init.down.sql", "000001_init.up.sql"}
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
	createIndexRe := regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+([a-z0-9_]+)`)
	indexes := make(map[string]bool)
	for _, m := range createIndexRe.FindAllStringSubmatch(upSQL, -1) {
		if indexes[m[1]] {
			t.Errorf("duplicate index name %s in 000001_init.up.sql", m[1])
		}
		indexes[m[1]] = true
	}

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
		if !indexes[idx] {
			t.Errorf("expected performance index %s in 000001_init.up.sql", idx)
		}
	}
	for _, obsolete := range []string{"idx_stats_board", "idx_ranked_ratings_board"} {
		if indexes[obsolete] {
			t.Errorf("obsolete index %s should be replaced in 000001_init.up.sql", obsolete)
		}
	}
}
