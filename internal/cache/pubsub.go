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

package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
)

const (
	invalidateChannel      = "blindcrate:cache:invalidate"
	subscribeRetryInterval = time.Second
)

var (
	instanceID = newInstanceID()
	startOnce  sync.Once
)

func newInstanceID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "inst"
	}
	return hex.EncodeToString(raw[:])
}

// Start 启动 Redis Pub/Sub 跨实例缓存失效监听; 未启用 Redis 时安全跳过, 多次调用幂等
func Start() {
	if db.Redis == nil {
		return
	}
	startOnce.Do(func() {
		go subscribeLoop()
	})
}

func subscribeLoop() {
	ctx := context.Background()
	for {
		sub := db.Redis.Subscribe(ctx, invalidateChannel)
		if _, err := sub.Receive(ctx); err != nil {
			_ = sub.Close()
			logger.ErrorF(ctx, "[Cache] subscribe %s failed: %v", invalidateChannel, err)
			time.Sleep(subscribeRetryInterval)
			continue
		}

		for msg := range sub.Channel() {
			handlePubSubMessage(msg.Payload)
		}
		_ = sub.Close()
		time.Sleep(subscribeRetryInterval)
	}
}

// encodePubSubMessage 构造带发送实例标识的广播负载: "<instanceID>|<target1>,<target2>"
func encodePubSubMessage(sender string, targets []string) string {
	return sender + "|" + strings.Join(targets, ",")
}

// handlePubSubMessage 处理跨实例失效广播, 跳过本实例发出的回声消息
func handlePubSubMessage(payload string) {
	sender, body, ok := strings.Cut(payload, "|")
	if !ok || body == "" || sender == instanceID {
		return
	}
	for _, target := range strings.Split(body, ",") {
		if target != "" {
			dispatchLocal(target)
		}
	}
}

// Invalidate 先同步失效本进程内的目标命名空间, 再通过 Redis Pub/Sub 通知其他 API/Worker 实例
//
// 必须在数据库写事务提交成功之后调用, 避免事务回滚或未提交时提前清空其他实例缓存。
func Invalidate(ctx context.Context, targets ...string) {
	unique := dedupeTargets(targets)
	if len(unique) == 0 {
		return
	}
	for _, target := range unique {
		dispatchLocal(target)
	}
	if db.Redis == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pubCtx := context.WithoutCancel(ctx)
	if err := db.Redis.Publish(pubCtx, invalidateChannel, encodePubSubMessage(instanceID, unique)).Err(); err != nil {
		logger.WarnF(pubCtx, "[Cache] publish invalidation %v failed: %v", unique, err)
	}
}

// InvalidateKey 仅失效指定命名空间下的单个键(如 auth_users:<userID>), 避免整表驱逐
func InvalidateKey(ctx context.Context, namespace, key string) {
	if namespace == "" || key == "" {
		return
	}
	Invalidate(ctx, namespace+":"+key)
}

func dedupeTargets(targets []string) []string {
	if len(targets) <= 1 {
		if len(targets) == 1 && targets[0] != "" {
			return targets
		}
		return nil
	}
	seen := make(map[string]struct{}, len(targets))
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}
