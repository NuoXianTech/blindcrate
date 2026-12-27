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

package venue

import (
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

const (
	// simulationSalt 模拟用的随机数的第二个种子
	simulationSalt = 0x9e3779b97f4a7c15

	// simulateShardSize 货仓价值模拟的固定逻辑分片大小, 结果与 CPU 核数无关
	simulateShardSize = 250
)

// shardStats 单个分片的模拟统计
type shardStats struct {
	count    int
	failures int
	pieces   int
	total    int64
}

// lineupPlan 只读的多档次模拟计划
type lineupPlan struct {
	tiers  []*depotPlan
	picker weightedPicker
}

// simulateTask 一项待执行的价值分布模拟任务
type simulateTask struct {
	runs        int
	valueFactor int32
	depot       *depotPlan // 与 lineup 二选一
	lineup      *lineupPlan
	out         *ValueStats
	values      []int64
	shards      []shardStats
}

// Simulate 用固定种子的 math/rand 快速生成 runs 个货仓, 统计摆放失败率和价值分布, 不影响 g 之后的生成
//
// 相同的配置得到相同的结果, 且与运行环境的 CPU 核数无关, 重新保存没改过的地图时推导出的金额不变。
func (g *Generator) Simulate(runs int, valueFactor int32) ValueStats {
	if runs <= 0 {
		return ValueStats{}
	}
	var out ValueStats
	runSimulateTasks([]simulateTask{{
		runs:        runs,
		valueFactor: valueFactor,
		depot:       g.currentPlan(),
		out:         &out,
	}})
	return out
}

// runSimulateTasks 把多个模拟任务按固定分片并行执行, 再按确定性顺序汇总统计
func runSimulateTasks(tasks []simulateTask) {
	type shardWork struct {
		task  int
		shard int
		start int
		count int
	}
	var works []shardWork
	for i := range tasks {
		t := &tasks[i]
		if t.runs <= 0 {
			continue
		}
		numShards := (t.runs + simulateShardSize - 1) / simulateShardSize
		t.values = make([]int64, t.runs)
		t.shards = make([]shardStats, numShards)
		for s := range numShards {
			start := s * simulateShardSize
			end := min(start+simulateShardSize, t.runs)
			works = append(works, shardWork{task: i, shard: s, start: start, count: end - start})
		}
	}
	if len(works) == 0 {
		return
	}

	execShard := func(w shardWork) {
		t := &tasks[w.task]
		seed := uint64(1) + uint64(w.shard)*simulationSalt
		var pcg rand.PCG
		pcg.Seed(seed, (uint64(1)+uint64(w.shard))^simulationSalt)
		rng := rand.New(&pcg)
		dst := t.values[w.start : w.start+w.count]
		var st shardStats
		if t.depot != nil {
			for range w.count {
				val, pieces, ok := t.depot.sample(rng, t.valueFactor)
				if !ok {
					st.failures++
					continue
				}
				dst[st.count] = val
				st.count++
				st.pieces += pieces
				st.total += val
			}
		} else {
			l := t.lineup
			single := len(l.tiers) == 1
			for range w.count {
				tier := 0
				if !single {
					tier = l.picker.pickRand(rng)
				}
				val, pieces, ok := l.tiers[tier].sample(rng, t.valueFactor)
				if !ok {
					st.failures++
					continue
				}
				dst[st.count] = val
				st.count++
				st.pieces += pieces
				st.total += val
			}
		}
		t.shards[w.shard] = st
	}

	workers := min(runtime.GOMAXPROCS(0), len(works))
	if workers <= 1 {
		for _, w := range works {
			execShard(w)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(works) {
						return
					}
					execShard(works[idx])
				}
			}()
		}
		wg.Wait()
	}

	// 每个任务的排序和分位数统计互相独立, 多任务时并行收尾
	finalize := func(t *simulateTask) {
		if t.runs <= 0 {
			return
		}
		var (
			n        int
			failures int
			pieces   int
			total    int64
		)
		for s, st := range t.shards {
			start := s * simulateShardSize
			if st.count > 0 && n != start {
				copy(t.values[n:n+st.count], t.values[start:start+st.count])
			}
			n += st.count
			failures += st.failures
			pieces += st.pieces
			total += st.total
		}
		*t.out = computeValueStats(t.runs, t.values[:n], failures, pieces, total)
	}

	if len(tasks) <= 1 || runtime.GOMAXPROCS(0) <= 1 {
		for i := range tasks {
			finalize(&tasks[i])
		}
		return
	}
	var wg sync.WaitGroup
	wg.Add(len(tasks))
	for i := range tasks {
		go func(t *simulateTask) {
			defer wg.Done()
			finalize(t)
		}(&tasks[i])
	}
	wg.Wait()
}

// computeValueStats 根据全部成功货仓的价值切片计算失败率、分位数和离散度
func computeValueStats(runs int, values []int64, failures, pieces int, total int64) ValueStats {
	stats := ValueStats{FailureRate: int32(failures * BasisPoints / runs)}
	if len(values) == 0 {
		return stats
	}
	slices.Sort(values)
	percentile := func(p int) int64 {
		return values[(len(values)-1)*p/100]
	}
	stats.Mean = total / int64(len(values))
	stats.P10, stats.P50, stats.P90 = percentile(10), percentile(50), percentile(90)
	stats.Max = values[len(values)-1]
	stats.MeanPieces = int32(pieces / len(values))
	if total > 0 {
		mean := float64(total) / float64(len(values))
		var squares float64
		for _, v := range values {
			d := float64(v) - mean
			squares += d * d
		}
		stats.CV = int32(math.Round(math.Sqrt(squares/float64(len(values))) / mean * BasisPoints))
	}
	return stats
}
