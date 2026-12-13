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

package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// recordedExec 记录假连接池收到的每条 SQL 语句与参数
type recordedExec struct {
	query string
	args  []any
}

// fakeConnPool 实现 gorm.ConnPool, 用于在无真实数据库时断言生成的锁与保存点 SQL 顺序
type fakeConnPool struct {
	execs   []recordedExec
	failSub string
	failErr error
}

func (f *fakeConnPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeConnPool) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	f.execs = append(f.execs, recordedExec{query: strings.TrimSpace(query), args: slices.Clone(args)})
	if f.failSub != "" && strings.Contains(query, f.failSub) {
		return nil, f.failErr
	}
	return fakeResult{}, nil
}

func (f *fakeConnPool) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeConnPool) QueryRowContext(context.Context, string, ...any) *sql.Row {
	return nil
}

type fakeResult struct{}

func (fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (fakeResult) RowsAffected() (int64, error) { return 1, nil }

func openFakeDB(t *testing.T, pool *fakeConnPool) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 pool,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		Logger:                 logger.Discard,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("open fake gorm db: %v", err)
	}
	return gdb
}

func TestLockAndLockShared(t *testing.T) {
	pool := &fakeConnPool{}
	tx := openFakeDB(t, pool)

	if err := Lock(tx, "shop:42"); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if err := LockShared(tx, "mailbox:broadcast:7"); err != nil {
		t.Fatalf("LockShared: %v", err)
	}

	if len(pool.execs) != 2 {
		t.Fatalf("got %d execs, want 2", len(pool.execs))
	}
	if !strings.Contains(pool.execs[0].query, "pg_advisory_xact_lock(hashtextextended(") {
		t.Errorf("Lock SQL = %q, want pg_advisory_xact_lock(hashtextextended(...))", pool.execs[0].query)
	}
	if len(pool.execs[0].args) != 1 || pool.execs[0].args[0] != "blindcrate:shop:42" {
		t.Errorf("Lock args = %v, want [blindcrate:shop:42]", pool.execs[0].args)
	}
	if !strings.Contains(pool.execs[1].query, "pg_advisory_xact_lock_shared(hashtextextended(") {
		t.Errorf("LockShared SQL = %q, want pg_advisory_xact_lock_shared(hashtextextended(...))", pool.execs[1].query)
	}
	if len(pool.execs[1].args) != 1 || pool.execs[1].args[0] != "blindcrate:mailbox:broadcast:7" {
		t.Errorf("LockShared args = %v, want [blindcrate:mailbox:broadcast:7]", pool.execs[1].args)
	}
}

func TestIsValidSavePointName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"mission_claim_all", true},
		{"sp1", true},
		{"_internal", true},
		{"", false},
		{"1invalid", false},
		{"bad-name", false},
		{"bad name", false},
		{"sp; DROP TABLE users", false},
	}
	for _, c := range cases {
		if got := isValidSavePointName(c.name); got != c.want {
			t.Errorf("%q: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWithSavePointSuccess(t *testing.T) {
	pool := &fakeConnPool{}
	tx := openFakeDB(t, pool)

	called := false
	err := WithSavePoint(tx, "sp_ok", func() error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("WithSavePoint: got %v, want nil", err)
	}
	if !called {
		t.Fatal("callback was not invoked")
	}
	want := []string{"SAVEPOINT sp_ok", "RELEASE SAVEPOINT sp_ok"}
	got := make([]string, len(pool.execs))
	for i, e := range pool.execs {
		got[i] = e.query
	}
	if !slices.Equal(got, want) {
		t.Errorf("SQL sequence = %v, want %v", got, want)
	}
}

func TestWithSavePointErrorRollsBackAndReleases(t *testing.T) {
	pool := &fakeConnPool{}
	tx := openFakeDB(t, pool)

	bizErr := errors.New("reward unavailable")
	err := WithSavePoint(tx, "sp_err", func() error {
		return bizErr
	})
	if !errors.Is(err, bizErr) {
		t.Fatalf("WithSavePoint: got %v, want %v", err, bizErr)
	}
	want := []string{"SAVEPOINT sp_err", "ROLLBACK TO SAVEPOINT sp_err", "RELEASE SAVEPOINT sp_err"}
	got := make([]string, len(pool.execs))
	for i, e := range pool.execs {
		got[i] = e.query
	}
	if !slices.Equal(got, want) {
		t.Errorf("SQL sequence = %v, want %v", got, want)
	}
}

func TestWithSavePointRollbackFailureReturnsDBError(t *testing.T) {
	dbErr := errors.New("connection lost")
	pool := &fakeConnPool{failSub: "ROLLBACK TO SAVEPOINT", failErr: dbErr}
	tx := openFakeDB(t, pool)

	bizErr := errors.New("skippable business error")
	err := WithSavePoint(tx, "sp_fail", func() error {
		return bizErr
	})
	if !errors.Is(err, dbErr) {
		t.Fatalf("WithSavePoint: got %v, want db error %v", err, dbErr)
	}
	if errors.Is(err, bizErr) {
		t.Fatalf("WithSavePoint should not mask rollback failure with business error")
	}
}

func TestWithSavePointInvalidName(t *testing.T) {
	pool := &fakeConnPool{}
	tx := openFakeDB(t, pool)

	if err := WithSavePoint(tx, "bad;name", func() error { return nil }); err == nil {
		t.Fatal("expected error for invalid savepoint name")
	}
	if err := ReleaseSavePoint(tx, "bad;name"); err == nil {
		t.Fatal("expected error for invalid savepoint name in ReleaseSavePoint")
	}
	if len(pool.execs) != 0 {
		t.Errorf("expected no SQL executed on invalid name, got %d", len(pool.execs))
	}
}
