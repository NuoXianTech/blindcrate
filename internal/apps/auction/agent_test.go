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

package auction

import (
	"context"
	"strings"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/redis/go-redis/v9"
)

func TestAgentModes(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		min, max int
		practice bool
	}{{venue.ModePve, 1, 1, true}, {venue.ModeRanked, rankedMinHumans, 4, false}} {
		vm := venueMode{kind: tc.kind, venue: &venue.Venue{IsEnabled: true, PveEnabled: true, RankedEnabled: true}}
		vm.venue.Pve.PracticeOnly = true
		if (tc.kind == venue.ModePve) != tc.practice {
			t.Fatal(tc.kind)
		}
		practice, err := vm.practice(nil, 1)
		if err != nil || practice != tc.practice || vm.MinHumans() != tc.min || vm.MaxHumans() != tc.max || !vm.venue.ModeEnabled(tc.kind) {
			t.Fatal(tc.kind)
		}
	}
}

func TestSharedControl(t *testing.T) {
	players := []match.Player{{UserID: 1, AgentTokenID: 7}, {UserID: 2}}
	for _, tc := range []struct {
		uid, token      uint64
		shared, allowed bool
	}{
		{1, 0, false, false}, {1, 0, true, true}, {2, 0, false, true}, {1, 8, true, false}, {3, 0, true, false},
	} {
		if err := checkControl(nil, nil, players, tc.uid, tc.token, tc.shared, false); (err == nil) != tc.allowed {
			t.Fatal(tc, err)
		}
	}
}

// 在 Redis 发布前截获网页消息，不连接外部服务。
type captureAgentPush struct{ frames []string }

func (*captureAgentPush) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*captureAgentPush) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *captureAgentPush) ProcessHook(_ redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "publish" {
			h.frames = append(h.frames, cmd.Args()[2].(string))
		}
		return nil
	}
}

func TestSyncAgentView(t *testing.T) {
	previous := db.Redis
	client := redis.NewClient(&redis.Options{})
	h := &captureAgentPush{}
	client.AddHook(h)
	db.Redis = client
	t.Cleanup(func() { db.Redis = previous; client.Close() })
	view := &AuctionView{Self: SelfView{Submitted: true, Bid: 125}}
	syncAgentView(t.Context(), 42, 0, view, nil)
	syncAgentView(t.Context(), 42, 7, nil, context.Canceled)
	if len(h.frames) != 0 {
		t.Fatal("unexpected push")
	}
	got, err := syncAgentView(t.Context(), 42, 7, view, nil)
	if err != nil || got != view || len(h.frames) != 1 {
		t.Fatalf("reply or push missing: %v", err)
	}
	frame := h.frames[0]
	if !strings.Contains(frame, ":42\n") || !strings.Contains(frame, MessageUpdated) || !strings.Contains(frame, `"bid":125`) {
		t.Fatal(frame)
	}
}
