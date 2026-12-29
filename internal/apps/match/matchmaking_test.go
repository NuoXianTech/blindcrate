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

package match

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEnterPhaseDeadline(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=localhost"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := tx.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	now := time.Now().Truncate(time.Second)
	t.Run("finish without a deadline", func(t *testing.T) {
		ctx, hooks := withCommitHooks(t.Context())
		m := &Match{ID: 42, Status: StatusPlaying, Phase: "bidding", PhaseEndsAt: &now, Round: 2, Version: 3}
		if err := enterPhase(tx.WithContext(ctx), m, &Phase{Finish: true, Round: 5}); err != nil {
			t.Fatal(err)
		}
		if m.Status != StatusFinished || m.FinishedAt == nil || m.Phase != "" || m.PhaseEndsAt != nil ||
			m.Round != 5 || m.Version != 4 || hooks.len() != 0 {
			t.Fatalf("unexpected final state: %+v, timers = %d", m, hooks.len())
		}
	})
	for _, tc := range []struct {
		name     string
		endsAt   time.Time
		duration time.Duration
	}{
		{"exact", now.Add(5*time.Second + 315*time.Millisecond), 0},
		{"overdue", now.Add(-time.Second), 0},
		{"relative", time.Time{}, 10 * time.Second},
		{"unlimited", time.Time{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, hooks := withCommitHooks(t.Context())
			m := &Match{ID: 42, PhaseEndsAt: &now}
			phase := &Phase{Name: "next", EndsAt: tc.endsAt, Duration: tc.duration}
			before := time.Now()
			if err := enterPhase(tx.WithContext(ctx), m, phase); err != nil {
				t.Fatal(err)
			}
			if !tc.endsAt.IsZero() {
				if m.PhaseEndsAt == nil || !m.PhaseEndsAt.Equal(tc.endsAt) || hooks.len() != 1 {
					t.Fatalf("deadline = %v, want %v and one post-commit timer, hooks = %d", m.PhaseEndsAt, tc.endsAt, hooks.len())
				}
				return
			}
			if hooks.len() != 0 {
				t.Fatal("unexpected deadline timer")
			}
			if tc.duration == 0 {
				if m.PhaseEndsAt != nil {
					t.Fatalf("unlimited phase has deadline %v", m.PhaseEndsAt)
				}
			} else if m.PhaseEndsAt == nil || m.PhaseEndsAt.Before(before.Add(tc.duration)) || m.PhaseEndsAt.After(time.Now().Add(tc.duration)) {
				t.Fatalf("wrong relative deadline %v", m.PhaseEndsAt)
			}
		})
	}
}

func TestQueueKeys(t *testing.T) {
	got := queueKeys("ranked:dock")
	want := []string{
		queueKeyPrefix + "ranked:dock",
		queueUsersKey,
		queueOriginsKey,
		queueModesKey,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queueKeys: got %v, want %v", got, want)
	}
}

func TestBuildUserMatchStatesSQL(t *testing.T) {
	for _, n := range []int{1, 4, 16} {
		sql := buildUserMatchStatesSQL(n)
		if placeholders := strings.Count(sql, "?"); placeholders != 1+n {
			t.Errorf("count=%d: got %d placeholders, want %d; sql=%s", n, placeholders, 1+n, sql)
		}
		if !strings.Contains(sql, "CROSS JOIN LATERAL") || !strings.Contains(sql, "ORDER BY match_id DESC LIMIT 1") {
			t.Errorf("count=%d: missing LATERAL LIMIT 1 index lookup: %s", n, sql)
		}
		if !strings.Contains(sql, activeMatchSelectExpr) {
			t.Errorf("count=%d: missing shared activeMatchSelectExpr: %s", n, sql)
		}
	}
}

func TestQueuedUserIDs(t *testing.T) {
	users := []queuedUser{
		{UserID: 10, JoinedAt: 1000},
		{UserID: 25, JoinedAt: 2000},
		{UserID: 7, JoinedAt: 3000},
	}
	got := queuedUserIDs(users)
	want := []uint64{10, 25, 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queuedUserIDs: got %v, want %v", got, want)
	}
	if empty := queuedUserIDs(nil); len(empty) != 0 {
		t.Errorf("queuedUserIDs(nil): got %v, want empty", empty)
	}
}

func TestPopScriptBoundedAndIndexed(t *testing.T) {
	if strings.Contains(popScriptSource, "0, -1") {
		t.Fatalf("popScript must bound ZRANGE scan window instead of 0, -1")
	}
	if !strings.Contains(popScriptSource, "ZRANGE', KEYS[1], 0, scanLimit - 1, 'WITHSCORES'") {
		t.Fatalf("popScript missing bounded ZRANGE scan")
	}
	if strings.Contains(popScriptSource, "cjson.encode") {
		t.Fatalf("popScript should reuse rawOrigins instead of re-encoding JSON")
	}
	for _, token := range []string{"usedIP", "usedDevice", "blockedRecent", "o._recent", "unpack(zremArgs)", "unpack(hdelArgs)"} {
		if !strings.Contains(popScriptSource, token) {
			t.Fatalf("popScript missing expected optimization token %q", token)
		}
	}
	if popScanLimit < maxPlayers {
		t.Fatalf("popScanLimit=%d must be >= maxPlayers=%d", popScanLimit, maxPlayers)
	}
}

func TestCollectStaleQueues(t *testing.T) {
	admitted := []queuedUser{
		{UserID: 1, MatchID: 10},
		{UserID: 2, MatchID: 11},
		{UserID: 3, MatchID: 12},
		{UserID: 4, MatchID: 13},
	}

	// 绝大多数正常开局所有玩家均已不在任何队列中, 应零分配返回空切片
	if got := collectStaleQueues(admitted, []interface{}{nil, nil, nil, nil}); len(got) != 0 {
		t.Fatalf("all-nil modes should produce empty stale list, got %+v", got)
	}

	got := collectStaleQueues(admitted, []interface{}{nil, "ranked:dock", "", "pve:dock"})
	want := []staleQueueEntry{
		{UserID: 2, ModeCode: "ranked:dock", MatchID: 11},
		{UserID: 4, ModeCode: "pve:dock", MatchID: 13},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collectStaleQueues() = %+v, want %+v", got, want)
	}
}

func TestDecodeQueuedUsers(t *testing.T) {
	got, err := decodeQueuedUsers([]string{"101", "1700000000000", "55", `{"match_id":"55"}`})
	if err != nil {
		t.Fatalf("decodeQueuedUsers failed: %v", err)
	}
	want := []queuedUser{{UserID: 101, JoinedAt: 1700000000000, MatchID: 55, Origin: `{"match_id":"55"}`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decodeQueuedUsers() = %+v, want %+v", got, want)
	}
	if _, err := decodeQueuedUsers([]string{"101", "1700"}); err == nil {
		t.Fatalf("expected error for malformed tuple length")
	}
}

func TestCancelMailContent(t *testing.T) {
	got := cancelMailContent("3sDJwHafSnOgPdkJ9tLIpA", "  节点异常  ", true)
	want := "你参与的对局 #3sDJwHafSnOgPdkJ9tLIpA 已被管理员取消。原因: 节点异常。已扣除的入场费与冻结资金已自动退还。"
	if got != want {
		t.Errorf("with reason & modeFound: got %q, want %q", got, want)
	}

	got = cancelMailContent("3sDJwHafSnOgPdkJ9tLIpA", "   ", false)
	want = "你参与的对局 #3sDJwHafSnOgPdkJ9tLIpA 已被管理员取消。该玩法已下线, 如有资金未退还请联系管理员处理。"
	if got != want {
		t.Errorf("without reason & unregistered mode: got %q, want %q", got, want)
	}
}
