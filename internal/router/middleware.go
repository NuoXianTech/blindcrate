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

package router

import (
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func loggerMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		rawPath := c.Request.URL.Path

		// 执行请求
		c.Next()

		ctx := c.Request.Context()
		status := c.Writer.Status()

		// 打印结构化请求日志, 跳过探针路径和未启用的日志级别
		if !isProbePath(rawPath) && logger.Enabled(zapcore.InfoLevel) {
			end := time.Now()
			path := rawPath
			if raw := c.Request.URL.RawQuery; raw != "" {
				path = rawPath + "?" + raw
			}
			logger.Info(
				ctx,
				"[LoggerMiddleware]",
				zap.String("method", c.Request.Method),
				zap.String("path", path),
				zap.Time("start_time", start),
				zap.Time("end_time", end),
				zap.Int64("latency_ms", end.Sub(start).Milliseconds()),
				zap.String("client_ip", c.ClientIP()),
				zap.Int("status", status),
				zap.Int("size", c.Writer.Size()),
			)
		}

		// 直接在 otelgin 建立的根 Span 上标记错误状态, 避免额外创建子 Span
		if status >= 400 {
			trace.SpanFromContext(ctx).SetStatus(codes.Error, strconv.Itoa(status))
		}
	}
}

// noStoreMiddleware 接口的响应与登录的用户有关, 不允许浏览器、反向代理和 CDN 缓存, 否则一个用户的响应会发给另一个用户
func noStoreMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

func isProbePath(path string) bool {
	return path == config.Config.App.APIPrefix+"/v1/health" ||
		path == config.Config.App.APIPrefix+"/v1/ready"
}
