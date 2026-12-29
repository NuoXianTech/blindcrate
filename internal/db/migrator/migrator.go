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
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Migrate 执行内嵌的 SQL 迁移
func Migrate() {
	if !config.Config.Database.Enabled {
		return
	}

	ctx := context.Background()
	sqlDB, err := db.DB(ctx).DB()
	if err != nil {
		log.Fatalf("[PostgreSQL] load sql db failed: %v\n", err)
	}
	// 从 GORM 连接池借出一个连接; WithConnection 模式下 Close 只归还该连接, 不会关闭连接池
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		log.Fatalf("[PostgreSQL] acquire migrate connection failed: %v\n", err)
	}

	src, err := iofs.New(migrationFS, "migrations")
	if err != nil {
		log.Fatalf("[PostgreSQL] load migrations failed: %v\n", err)
	}
	driver, err := migratepg.WithConnection(ctx, conn, &migratepg.Config{})
	if err != nil {
		log.Fatalf("[PostgreSQL] init migrate driver failed: %v\n", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	if err != nil {
		log.Fatalf("[PostgreSQL] init migrate failed: %v\n", err)
	}
	defer m.Close()

	// 在 migrate 写入 dirty 标记前检查已有数据。禁止将旧条件静默替换为放行规则。
	if current, dirty, versionErr := m.Version(); versionErr == nil && current == 1 && !dirty {
		if err := checkExpressions(ctx, conn); err != nil {
			log.Fatalf("[PostgreSQL] condition preflight failed: %v", err)
		}
	}
	if err = m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		log.Fatalf("[PostgreSQL] versioned migrate failed: %v\n", err)
	}
	version, dirty, _ := m.Version()
	log.Printf("[PostgreSQL] versioned migrate success, version=%d dirty=%v\n", version, dirty)
}

func checkExpressions(ctx context.Context, conn interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) error {
	for _, table := range []string{"venues", "shop_items", "missions", "mail_broadcasts", "redeem_batches"} {
		rows, err := conn.QueryContext(ctx, "SELECT id, requirements FROM "+table)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uint64
			var raw []byte
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return err
			}
			if _, err := engine.Parse(raw); err != nil {
				rows.Close()
				return fmt.Errorf("%s id=%d requirements: %w", table, id, err)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}
