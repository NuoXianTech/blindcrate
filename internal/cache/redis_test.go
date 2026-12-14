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
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRedisStore_SingleflightAndCancel(t *testing.T) {
	store := NewRedis[string]("test", time.Minute, time.Second)
	var loads atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	loader := func(ctx context.Context) (string, error) {
		loads.Add(1)
		close(started)
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	var (
		wg        sync.WaitGroup
		errCancel error
		valWaiter string
		errWaiter error
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, errCancel = store.Get(cancelCtx, "k1", loader)
	}()

	<-started

	// 第二个调用复用同一个 singleflight 回源; 取消第一个请求不应影响第二个调用拿到结果
	wg.Add(1)
	go func() {
		defer wg.Done()
		valWaiter, errWaiter = store.Get(context.Background(), "k1", loader)
	}()

	time.Sleep(15 * time.Millisecond)
	cancel()
	close(release)
	wg.Wait()

	if !errors.Is(errCancel, context.Canceled) {
		t.Errorf("cancelled caller: got %v, want context.Canceled", errCancel)
	}
	if errWaiter != nil || valWaiter != "ok" {
		t.Errorf("waiter: got (%q, %v), want (\"ok\", nil)", valWaiter, errWaiter)
	}
	if got := loads.Load(); got != 1 {
		t.Errorf("loads = %d, want 1", got)
	}
}

func TestRedisStore_ErrorAndNilRedis(t *testing.T) {
	store := NewRedisWithCodec("custom", time.Minute, time.Second, RedisCodec[int]{
		Encode: func(v int) ([]byte, error) { return []byte{byte(v)}, nil },
		Decode: func(b []byte) (int, error) {
			if len(b) != 1 {
				return 0, errors.New("bad")
			}
			return int(b[0]), nil
		},
	})
	store.Delete(context.Background(), "k")

	wantErr := errors.New("db down")
	got, err := store.Get(context.Background(), "k", func(context.Context) (int, error) {
		return 42, wantErr
	})
	if !errors.Is(err, wantErr) || got != 0 {
		t.Errorf("error path: got (%d, %v), want (0, %v)", got, err, wantErr)
	}

	got, err = store.Get(context.Background(), "k", func(context.Context) (int, error) {
		return 7, nil
	})
	if err != nil || got != 7 {
		t.Errorf("success path: got (%d, %v), want (7, nil)", got, err)
	}
}
