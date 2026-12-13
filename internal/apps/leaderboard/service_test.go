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

package leaderboard

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
)

// TestStatsPeriod 累计和当天不需要查库, 赛季需要查询赛季表
func TestStatsPeriod(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	if got, current, err := statsPeriod(nil, PeriodTotal, now); err != nil || got != stats.PeriodTotal || current != nil {
		t.Errorf("total: got %s, %v, %v", got, current, err)
	}
	if got, current, err := statsPeriod(nil, PeriodDay, now); err != nil || got != stats.PeriodDay(now) || current != nil {
		t.Errorf("day: got %s, %v, %v", got, current, err)
	}
}

// TestValidateFields 只校验不需要查库的字段, 指标在最后校验, 前面的字段不合法时不会查库
func TestValidateFields(t *testing.T) {
	valid := Board{Code: "ranked_wins", Name: "排位胜场", Metric: "wins", Scope: "mode:ranked", Period: PeriodTotal, Size: DefaultSize}
	cases := []struct {
		name   string
		modify func(b *Board)
		want   string
	}{
		{"code upper", func(b *Board) { b.Code = "Ranked" }, CodeInvalid},
		{"code empty", func(b *Board) { b.Code = "" }, CodeInvalid},
		{"name empty", func(b *Board) { b.Name = "" }, NameInvalid},
		{"scope invalid", func(b *Board) { b.Scope = "mode:" }, ScopeInvalid},
		{"period week", func(b *Board) { b.Period = "week" }, PeriodInvalid},
		{"size small", func(b *Board) { b.Size = MinSize - 1 }, SizeInvalid},
		{"size large", func(b *Board) { b.Size = MaxSize + 1 }, SizeInvalid},
		{"min matches negative", func(b *Board) { b.MinMatches = -1 }, MinMatchesInvalid},
		{"rating scope", func(b *Board) { b.Metric, b.Period = MetricRating, PeriodSeason }, RatingBoardInvalid},
		{"rating period", func(b *Board) { b.Metric, b.Scope = MetricRating, stats.ScopeAll }, RatingBoardInvalid},
	}
	for _, c := range cases {
		b := valid
		c.modify(&b)
		if err := Validate(nil, &b); err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}
}

// TestValidateRating 段位分榜单不需要查库
func TestValidateRating(t *testing.T) {
	b := Board{Code: "season_rating", Name: "段位分", Metric: MetricRating, Scope: stats.ScopeAll, Period: PeriodSeason, Size: DefaultSize}
	if err := Validate(nil, &b); err != nil {
		t.Errorf("rating: got %v", err)
	}
	if name, err := metricName(nil, MetricRating); err != nil || name != ratingName {
		t.Errorf("rating name: got %q, %v", name, err)
	}
}

func TestMetricNameRegistered(t *testing.T) {
	name, err := metricName(nil, stats.MetricWins)
	if err != nil || name == "" {
		t.Errorf("wins: got %q, %v", name, err)
	}
	if _, err := metricName(nil, "unknown"); err == nil || err.Error() != MetricInvalid {
		t.Errorf("unknown: got %v", err)
	}
}

func TestEncodeDecodeMine(t *testing.T) {
	cases := []Mine{
		{Rank: 0, Value: 0},
		{Rank: 1, Value: 123456},
		{Rank: 9999, Value: -5000},
	}
	for _, want := range cases {
		raw := encodeMine(want)
		got, ok := decodeMine(raw)
		if !ok || got != want {
			t.Errorf("round-trip %+v via %q: got %+v, ok=%v", want, raw, got, ok)
		}
	}
	for _, bad := range []string{"", "123", "-1:100", "abc:100", "1:xyz", "1:2:3"} {
		if _, ok := decodeMine(bad); ok {
			t.Errorf("expected invalid entry %q to fail decode", bad)
		}
	}
}

func TestMineCacheKey(t *testing.T) {
	if got, want := mineCacheKey("wins:100:total", 42), mineCacheKeyPrefix+"wins:100:total:42"; got != want {
		t.Errorf("mineCacheKey: got %q, want %q", got, want)
	}
}

func TestResolveMineFromTop(t *testing.T) {
	top := []rankedRow{
		{UserID: 10, Value: 500},
		{UserID: 20, Value: 400},
		{UserID: 30, Value: -50},
	}
	if got, ok := resolveMineFromTop(top, 20); !ok || got != (Mine{Rank: 2, Value: 400}) {
		t.Errorf("hit: got %+v, %v", got, ok)
	}
	if got, ok := resolveMineFromTop(top, 30); !ok || got != (Mine{Rank: 3, Value: -50}) {
		t.Errorf("last: got %+v, %v", got, ok)
	}
	if _, ok := resolveMineFromTop(top, 99); ok {
		t.Errorf("expected miss for absent user")
	}
}

func TestNewRankSnapshot(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)

	empty := newRankSnapshot(nil, 3)
	if !empty.meta.Complete || empty.meta.Count != 0 || empty.meta.Cutoff != nil || len(empty.entries) != 0 {
		t.Errorf("empty snapshot: %+v", empty)
	}

	exactRows := []rankSnapshotRow{
		{UserID: 1, Value: 300, UpdatedAt: base},
		{UserID: 2, Value: 200, UpdatedAt: base.Add(time.Second)},
		{UserID: 3, Value: 0, UpdatedAt: base.Add(2 * time.Second)},
	}
	exact := newRankSnapshot(exactRows, 3)
	if !exact.meta.Complete || exact.meta.Count != 3 || exact.meta.Cutoff != nil {
		t.Errorf("exact snapshot meta: %+v", exact.meta)
	}
	if exact.entries[2] != (Mine{Rank: 2, Value: 200}) {
		t.Errorf("exact entry 2: %+v", exact.entries[2])
	}

	overRows := append(exactRows, rankSnapshotRow{UserID: 4, Value: -50, UpdatedAt: base.Add(3 * time.Second)})
	over := newRankSnapshot(overRows, 3)
	if over.meta.Complete || over.meta.Count != 3 {
		t.Errorf("overflow meta: %+v", over.meta)
	}
	wantCutoff := rankCutoff{Value: 0, UpdatedNS: base.Add(2 * time.Second).UnixNano(), UserID: 3}
	if over.meta.Cutoff == nil || *over.meta.Cutoff != wantCutoff {
		t.Errorf("overflow cutoff mismatch: got %+v, want %+v", over.meta.Cutoff, wantCutoff)
	}
	if _, exists := over.entries[4]; exists {
		t.Errorf("overflow row should be truncated from entries")
	}

	// 验证截断值为 0(如净收益榜单)经 JSON 序列化反序列化后不会因 omitempty 丢失
	rawMeta, err := json.Marshal(over.meta)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	var decoded rankSnapshotMeta
	if err := json.Unmarshal(rawMeta, &decoded); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if decoded.Cutoff == nil || *decoded.Cutoff != wantCutoff {
		t.Errorf("decoded cutoff mismatch: got %+v, want %+v (raw=%s)", decoded.Cutoff, wantCutoff, rawMeta)
	}
}

func TestIsAfterCutoff(t *testing.T) {
	cutoffTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	cutoff := rankCutoff{
		Value:     100,
		UpdatedNS: cutoffTime.UnixNano(),
		UserID:    50,
	}
	cases := []struct {
		name      string
		value     int64
		updatedAt time.Time
		userID    uint64
		want      bool
	}{
		{"higher value", 101, cutoffTime.Add(time.Hour), 999, false},
		{"lower value", 99, cutoffTime.Add(-time.Hour), 1, true},
		{"same value earlier time", 100, cutoffTime.Add(-time.Microsecond), 999, false},
		{"same value later time", 100, cutoffTime.Add(time.Microsecond), 1, true},
		{"same value same time smaller id", 100, cutoffTime, 49, false},
		{"exact cutoff", 100, cutoffTime, 50, false},
		{"same value same time larger id", 100, cutoffTime, 51, true},
	}
	for _, c := range cases {
		if got := isAfterCutoff(c.value, c.updatedAt, c.userID, cutoff); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDoSingleflightCoalescesAndIsolatesCancel(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	cancelCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(2)

	var err1 error
	go func() {
		defer wg.Done()
		_, err1 = doSingleflight(cancelCtx, "test:coalesce", func(sfCtx context.Context) (int, error) {
			calls.Add(1)
			close(started)
			<-release
			if sfCtx.Err() != nil {
				return 0, sfCtx.Err()
			}
			return 42, nil
		})
	}()

	<-started

	var (
		got2 int
		err2 error
	)
	go func() {
		defer wg.Done()
		got2, err2 = doSingleflight(context.Background(), "test:coalesce", func(context.Context) (int, error) {
			calls.Add(1)
			return 99, nil
		})
	}()

	// 给第二个等待者挂上 singleflight 的时间, 再取消第一个请求
	time.Sleep(15 * time.Millisecond)
	cancel()
	close(release)
	wg.Wait()

	if err1 != context.Canceled {
		t.Errorf("first caller expected context.Canceled, got %v", err1)
	}
	if err2 != nil || got2 != 42 {
		t.Errorf("second caller expected (42, nil), got (%d, %v)", got2, err2)
	}
	if calls.Load() != 1 {
		t.Errorf("expected single underlying call, got %d", calls.Load())
	}
}
