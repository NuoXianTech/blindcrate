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
	"encoding/json"
	"errors"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

// defaultRedisLoadTimeout 未指定回源超时时的默认单次数据库回源超时
const defaultRedisLoadTimeout = 5 * time.Second

// RedisCodec 定义 RedisStore 的自定义编解码器; 未提供时默认使用 JSON
type RedisCodec[T any] struct {
	Encode func(T) ([]byte, error)
	Decode func([]byte) (T, error)
}

// RedisStore 面向多实例共享热数据的 Redis 缓存, 内置 singleflight 防击穿与脱离请求取消的超时回源
//
// Redis 未启用或读写失败时只记录告警并透明回源, 不影响业务结果。
type RedisStore[T any] struct {
	name    string
	ttl     time.Duration
	timeout time.Duration
	encode  func(T) ([]byte, error)
	decode  func([]byte) (T, error)
	group   singleflight.Group
}

// NewRedis 创建一个使用 JSON 编解码的 Redis 共享缓存
func NewRedis[T any](name string, ttl, loadTimeout time.Duration) *RedisStore[T] {
	return NewRedisWithCodec(name, ttl, loadTimeout, RedisCodec[T]{
		Encode: func(v T) ([]byte, error) {
			return json.Marshal(v)
		},
		Decode: func(raw []byte) (T, error) {
			var v T
			err := json.Unmarshal(raw, &v)
			return v, err
		},
	})
}

// NewRedisWithCodec 创建一个使用自定义编解码器的 Redis 共享缓存(如紧凑字符串格式)
func NewRedisWithCodec[T any](name string, ttl, loadTimeout time.Duration, codec RedisCodec[T]) *RedisStore[T] {
	if ttl <= 0 {
		ttl = DefaultConfigTTL
	}
	if loadTimeout <= 0 {
		loadTimeout = defaultRedisLoadTimeout
	}
	if codec.Encode == nil || codec.Decode == nil {
		panic("cache: redis codec encode and decode are required")
	}
	return &RedisStore[T]{
		name:    name,
		ttl:     ttl,
		timeout: loadTimeout,
		encode:  codec.Encode,
		decode:  codec.Decode,
	}
}

// Get 优先从 Redis 读取 key 对应的缓存值; 未命中或反序列化失败时通过 singleflight 合并回源并回填 Redis
func (s *RedisStore[T]) Get(ctx context.Context, key string, loader func(context.Context) (T, error)) (T, error) {
	ctx = safeContext(ctx)
	if db.Redis != nil {
		raw, err := db.Redis.Get(ctx, key).Bytes()
		if err == nil {
			if val, err := s.decode(raw); err == nil {
				return val, nil
			}
		} else if !errors.Is(err, redis.Nil) {
			logger.WarnF(ctx, "[Cache:%s] read %s failed: %v", s.name, key, err)
		}
	}

	ch := s.group.DoChan(key, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.timeout)
		defer cancel()

		val, err := loader(sfCtx)
		if err != nil {
			return nil, err
		}
		if db.Redis != nil {
			if raw, err := s.encode(val); err == nil {
				if err := db.Redis.Set(sfCtx, key, raw, s.ttl).Err(); err != nil {
					logger.WarnF(sfCtx, "[Cache:%s] write %s failed: %v", s.name, key, err)
				}
			}
		}
		return val, nil
	})
	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			var zero T
			return zero, res.Err
		}
		return res.Val.(T), nil
	}
}

// Delete 主动删除一个或多个 Redis 缓存键; 未启用 Redis 或删除失败时只记录告警
func (s *RedisStore[T]) Delete(ctx context.Context, keys ...string) {
	if db.Redis == nil || len(keys) == 0 {
		return
	}
	ctx = safeContext(ctx)
	if err := db.Redis.Del(ctx, keys...).Err(); err != nil {
		logger.WarnF(ctx, "[Cache:%s] delete %v failed: %v", s.name, keys, err)
	}
}
