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
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/task"
)

func TestBuildAsynqConfig(t *testing.T) {
	cfg := buildAsynqConfig(0)
	if cfg.Concurrency != defaultWorkerConcurrency {
		t.Fatalf("default concurrency = %d, want %d", cfg.Concurrency, defaultWorkerConcurrency)
	}
	if cfg.StrictPriority {
		t.Fatal("StrictPriority should be false to prevent starving default/low queues")
	}
	if cfg.DelayedTaskCheckInterval != 500*time.Millisecond {
		t.Fatalf("DelayedTaskCheckInterval = %v, want 500ms", cfg.DelayedTaskCheckInterval)
	}
	if cfg.ShutdownTimeout != 3*time.Minute {
		t.Fatalf("ShutdownTimeout = %v, want 3m", cfg.ShutdownTimeout)
	}
	if cfg.Queues[task.QueueCritical] != 10 || cfg.Queues[task.QueueDefault] != 5 || cfg.Queues[task.QueueLow] != 1 {
		t.Fatalf("unexpected queue weights: %+v", cfg.Queues)
	}

	custom := buildAsynqConfig(64)
	if custom.Concurrency != 64 {
		t.Fatalf("custom concurrency = %d, want 64", custom.Concurrency)
	}
}
