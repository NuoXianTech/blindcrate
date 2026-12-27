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

package loot

import (
	"math/rand/v2"
	"sync"
	"testing"
)

func TestNewCryptoRandAndRandInt64N(t *testing.T) {
	rng1 := NewCryptoRand()
	rng2 := NewCryptoRand()

	// 两个独立播种的 ChaCha8 实例应产生不同的随机序列
	same := true
	for range 8 {
		a, b := rng1.Int64N(1<<60), rng2.Int64N(1<<60)
		if a < 0 || a >= 1<<60 || b < 0 || b >= 1<<60 {
			t.Fatalf("out of range: a=%d b=%d", a, b)
		}
		if a != b {
			same = false
		}
	}
	if same {
		t.Fatalf("two independent NewCryptoRand instances produced identical sequences")
	}

	// 并发调用 RandInt64N 验证 sync.Pool 独占归还安全性与范围约束
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				v := RandInt64N(100)
				if v < 0 || v >= 100 {
					t.Errorf("RandInt64N(100) = %d out of range", v)
				}
			}
		}()
	}
	wg.Wait()

	// n <= 0 时必须 panic
	for _, bad := range []int64{0, -1, -100} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("RandInt64N(%d) did not panic", bad)
				}
			}()
			_ = RandInt64N(bad)
		}()
	}
}

func TestDrawWith(t *testing.T) {
	entries := []EntryDetail{
		{Entry: Entry{ID: 1, ItemID: 10, Weight: 1, MinQuantity: 1, MaxQuantity: 1}},
		{Entry: Entry{ID: 2, Currency: "chip", Weight: 3, MinQuantity: 5, MaxQuantity: 10}},
	}
	weights := entryWeights(entries)
	rng := rand.New(rand.NewPCG(7, 11))

	counts := map[uint64]int{}
	for range 200 {
		d := drawWith(entries, weights, rng.Int64N)
		counts[d.EntryID]++
		switch d.EntryID {
		case 1:
			if d.ItemID != 10 || d.Quantity != 1 {
				t.Fatalf("unexpected item drop: %+v", d)
			}
		case 2:
			if d.Currency != "chip" || d.Quantity < 5 || d.Quantity > 10 {
				t.Fatalf("unexpected currency drop: %+v", d)
			}
		default:
			t.Fatalf("unknown entry id %d", d.EntryID)
		}
	}
	if counts[1] == 0 || counts[2] <= counts[1] {
		t.Errorf("unexpected weight distribution: %v", counts)
	}
}
