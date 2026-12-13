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
	"context"
	"fmt"
	"log"

	"github.com/uptrace/opentelemetry-go-extra/otelzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var logger *otelzap.Logger

func init() {
	logWriter, err := GetLogWriter()
	if err != nil {
		log.Fatalf("[Logger] get log writer err: %v\n", err)
	}

	level := getLogLevel()
	logger = newLogger(logWriter, getEncoder(), level)
}

// newLogger 创建带 OTel 关联的日志器; 经由 InfoF/Info -> logf/logWithFields -> writeLog 3 层转发后调用 otelzap
func newLogger(writer zapcore.WriteSyncer, encoder zapcore.Encoder, level zapcore.Level) *otelzap.Logger {
	zapLogger := zap.New(
		zapcore.NewCore(encoder, writer, level),
		zap.AddCaller(),
		zap.AddCallerSkip(3),
	)
	return otelzap.New(
		zapLogger,
		otelzap.WithMinLevel(otelMinLevel(level)),
	)
}

// otelMinLevel 仅对 Warn 及以上日志附加 OTel Span Event, 避免高频 Info/Debug 日志撑爆链路 Span
func otelMinLevel(level zapcore.Level) zapcore.Level {
	if level < zapcore.WarnLevel {
		return zapcore.WarnLevel
	}
	return level
}

// Enabled 判断当前日志级别是否启用, 调用方可在高开销参数拼装前提前短路
func Enabled(level zapcore.Level) bool {
	return logger.Core().Enabled(level)
}

// Sync 刷新日志缓冲区, 进程退出前通过 defer 调用
func Sync() {
	_ = logger.Sync()
}

// logf 统一的格式化日志入口, 先判级别再执行 fmt.Sprintf 和 Trace 字段提取
func logf(ctx context.Context, level zapcore.Level, format string, args ...interface{}) {
	if !logger.Core().Enabled(level) {
		return
	}
	writeLog(ctx, level, fmt.Sprintf(format, args...), getTraceIDFields(ctx))
}

// logWithFields 统一的结构化字段日志入口, 避免调用方手动 json.Marshal 或 fmt.Sprintf
func logWithFields(ctx context.Context, level zapcore.Level, msg string, fields ...zap.Field) {
	if !logger.Core().Enabled(level) {
		return
	}
	traceFields := getTraceIDFields(ctx)
	allFields := make([]zap.Field, 0, len(traceFields)+len(fields))
	allFields = append(allFields, traceFields...)
	allFields = append(allFields, fields...)
	writeLog(ctx, level, msg, allFields)
}

func writeLog(ctx context.Context, level zapcore.Level, msg string, fields []zap.Field) {
	switch level {
	case zapcore.DebugLevel:
		logger.DebugContext(ctx, msg, fields...)
	case zapcore.InfoLevel:
		logger.InfoContext(ctx, msg, fields...)
	case zapcore.WarnLevel:
		logger.WarnContext(ctx, msg, fields...)
	case zapcore.ErrorLevel:
		logger.ErrorContext(ctx, msg, fields...)
	}
}

func Debug(ctx context.Context, msg string, fields ...zap.Field) {
	logWithFields(ctx, zapcore.DebugLevel, msg, fields...)
}

func Info(ctx context.Context, msg string, fields ...zap.Field) {
	logWithFields(ctx, zapcore.InfoLevel, msg, fields...)
}

func Warn(ctx context.Context, msg string, fields ...zap.Field) {
	logWithFields(ctx, zapcore.WarnLevel, msg, fields...)
}

func Error(ctx context.Context, msg string, fields ...zap.Field) {
	logWithFields(ctx, zapcore.ErrorLevel, msg, fields...)
}

func DebugF(ctx context.Context, format string, args ...interface{}) {
	logf(ctx, zapcore.DebugLevel, format, args...)
}

func InfoF(ctx context.Context, format string, args ...interface{}) {
	logf(ctx, zapcore.InfoLevel, format, args...)
}

func WarnF(ctx context.Context, format string, args ...interface{}) {
	logf(ctx, zapcore.WarnLevel, format, args...)
}

func ErrorF(ctx context.Context, format string, args ...interface{}) {
	logf(ctx, zapcore.ErrorLevel, format, args...)
}
