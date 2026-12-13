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
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in   string
		want gormLogger.LogLevel
	}{
		{"silent", gormLogger.Silent},
		{"error", gormLogger.Error},
		{"warn", gormLogger.Warn},
		{"WARN", gormLogger.Warn},
		{"info", gormLogger.Info},
		{"", gormLogger.Warn},
		{"unknown", gormLogger.Warn},
	}
	for _, tc := range cases {
		if got := parseLogLevel(tc.in); got != tc.want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestGormZapLogger_TraceSkipsSQLFormatOnFastQueryAtWarn(t *testing.T) {
	l := &gormZapLogger{
		logLevel:                  gormLogger.Warn,
		slowThreshold:             200 * time.Millisecond,
		ignoreRecordNotFoundError: true,
	}

	called := 0
	fc := func() (string, int64) {
		called++
		return "SELECT 1", 1
	}

	// 普通快查询在 Warn 级别下不应调用 fc() 拼装完整 SQL
	l.Trace(context.Background(), time.Now(), fc, nil)
	if called != 0 {
		t.Fatalf("fc called %d times on fast query at warn level, want 0", called)
	}

	// ignoreRecordNotFoundError=true 时不应对 ErrRecordNotFound 调用 fc()
	l.Trace(context.Background(), time.Now(), fc, gorm.ErrRecordNotFound)
	if called != 0 {
		t.Fatalf("fc called %d times on ignored ErrRecordNotFound, want 0", called)
	}

	// 慢查询应调用 fc()
	l.Trace(context.Background(), time.Now().Add(-300*time.Millisecond), fc, nil)
	if called != 1 {
		t.Fatalf("fc called %d times on slow query, want 1", called)
	}

	// 普通数据库错误应调用 fc()
	l.Trace(context.Background(), time.Now(), fc, errors.New("boom"))
	if called != 2 {
		t.Fatalf("fc called %d times on db error, want 2", called)
	}
}

func TestFormatRows(t *testing.T) {
	if got := formatRows(-1); got != "-" {
		t.Fatalf("formatRows(-1) = %q, want -", got)
	}
	if got := formatRows(0); got != "0" {
		t.Fatalf("formatRows(0) = %q, want 0", got)
	}
	if got := formatRows(42); got != "42" {
		t.Fatalf("formatRows(42) = %q, want 42", got)
	}
}
