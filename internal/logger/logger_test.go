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

package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type countingStringer struct {
	calls int
}

func (c *countingStringer) String() string {
	c.calls++
	return "evaluated"
}

func withTestLogger(t *testing.T, level zapcore.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := logger
	enc := zapcore.NewJSONEncoder(zapcore.EncoderConfig{
		LevelKey:     "level",
		CallerKey:    "caller",
		MessageKey:   "msg",
		EncodeLevel:  zapcore.LowercaseLevelEncoder,
		EncodeCaller: zapcore.ShortCallerEncoder,
	})
	logger = newLogger(zapcore.AddSync(&buf), enc, level)
	t.Cleanup(func() {
		logger = orig
	})
	return &buf
}

func TestLogger_LazyEvaluationAndCaller(t *testing.T) {
	buf := withTestLogger(t, zapcore.InfoLevel)

	// Debug 级别未启用时不应触发 fmt.Sprintf 对参数的求值
	arg := &countingStringer{}
	DebugF(context.Background(), "ignored %s", arg)
	if arg.calls != 0 {
		t.Fatalf("DebugF evaluated arg %d times when level is info, want 0", arg.calls)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected empty buffer for disabled debug log, got %q", buf.String())
	}

	// InfoF 应正确求值且 caller 指向当前测试文件而非 logger.go
	InfoF(context.Background(), "hello %s", arg)
	if arg.calls != 1 {
		t.Fatalf("InfoF evaluated arg %d times, want 1", arg.calls)
	}
	var entry map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal log json failed: %v (raw=%q)", err, buf.String())
	}
	if entry["msg"] != "hello evaluated" {
		t.Fatalf("msg = %v, want %q", entry["msg"], "hello evaluated")
	}
	caller, _ := entry["caller"].(string)
	if !strings.HasPrefix(caller, "logger/logger_test.go:") {
		t.Fatalf("caller = %q, want prefix logger/logger_test.go:", caller)
	}
}

func TestLogger_StructuredFieldsAndCaller(t *testing.T) {
	buf := withTestLogger(t, zapcore.InfoLevel)

	Info(context.Background(), "[Audit]", zap.Uint64("user_id", 99), zap.String("path", "/api/v1/test"))

	var entry map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal log json failed: %v", err)
	}
	if entry["msg"] != "[Audit]" {
		t.Fatalf("msg = %v, want [Audit]", entry["msg"])
	}
	if entry["user_id"] != float64(99) || entry["path"] != "/api/v1/test" {
		t.Fatalf("unexpected structured fields: %+v", entry)
	}
	caller, _ := entry["caller"].(string)
	if !strings.HasPrefix(caller, "logger/logger_test.go:") {
		t.Fatalf("caller = %q, want prefix logger/logger_test.go:", caller)
	}
}

func TestOtelMinLevel(t *testing.T) {
	cases := []struct {
		in   zapcore.Level
		want zapcore.Level
	}{
		{zapcore.DebugLevel, zapcore.WarnLevel},
		{zapcore.InfoLevel, zapcore.WarnLevel},
		{zapcore.WarnLevel, zapcore.WarnLevel},
		{zapcore.ErrorLevel, zapcore.ErrorLevel},
	}
	for _, tc := range cases {
		if got := otelMinLevel(tc.in); got != tc.want {
			t.Errorf("otelMinLevel(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
