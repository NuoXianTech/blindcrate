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

package worker

import (
	"context"
	"errors"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/otel_trace"
	"github.com/NuoXianTech/blindcrate/internal/task"
	"github.com/hibiken/asynq"
)

const (
	// defaultWorkerConcurrency 未配置或配置非法时的默认并发任务数
	defaultWorkerConcurrency = 32
	// workerShutdownTimeout 退出前等待在途任务完成的超时时间
	workerShutdownTimeout = 3 * time.Minute
	// delayedTaskCheckInterval 检查延迟任务到期的轮询间隔, 兼顾对局阶段准时推进与 Redis 轮询开销
	delayedTaskCheckInterval = 500 * time.Millisecond
)

// buildAsynqConfig 构造 Asynq Worker 配置
//
// 采用加权优先级(critical:10 / default:5 / low:1, 关闭 StrictPriority), 避免高并发对局超时洪峰饿死常规与低优先级队列。
func buildAsynqConfig(concurrency int) asynq.Config {
	if concurrency <= 0 {
		concurrency = defaultWorkerConcurrency
	}
	return asynq.Config{
		Concurrency:              concurrency,
		ShutdownTimeout:          workerShutdownTimeout,
		DelayedTaskCheckInterval: delayedTaskCheckInterval,
		Queues: map[string]int{
			task.QueueCritical: 10,
			task.QueueDefault:  5,
			task.QueueLow:      1,
		},
		StrictPriority: false,
	}
}

// StartWorker 启动任务处理服务, 从队列取出任务交给注册的处理函数, 阻塞到收到退出信号为止
//
// 可以运行多个实例; 收到退出信号后最多等 3 分钟让正在处理的任务完成, 没完成的任务会重新入队。
func StartWorker() error {
	defer logger.Sync()
	defer otel_trace.Shutdown(context.Background())

	if db.Redis == nil {
		return errors.New("worker: redis is disabled")
	}

	// 启动跨实例配置缓存失效订阅
	cache.Start()

	asynqServer := asynq.NewServerFromRedisClient(
		db.Redis,
		buildAsynqConfig(config.Config.Worker.Concurrency),
	)

	// 注册任务处理器
	mux := asynq.NewServeMux()
	mux.Use(taskLoggingMiddleware)
	// 处理函数由各模块登记, 见 task.Register; 入口需要导入 apps/all, 否则模块的 init 不会执行
	for _, job := range task.Jobs() {
		mux.HandleFunc(job.Type, job.Handler)
	}

	// 启动服务
	return asynqServer.Run(mux)
}
