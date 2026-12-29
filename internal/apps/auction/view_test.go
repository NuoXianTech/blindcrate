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
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type noopConnPool struct{}

func (noopConnPool) PrepareContext(context.Context, string) (*sql.Stmt, error) { return nil, nil }
func (noopConnPool) ExecContext(context.Context, string, ...interface{}) (sql.Result, error) {
	return nil, nil
}
func (noopConnPool) QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error) {
	return nil, nil
}
func (noopConnPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row { return nil }

// TestPublicViewSharedAcrossViewers 验证广播时单次构建 PublicView 并由 playerView 叠加个人状态与逐人 view 完全等价且相互隔离
func TestPublicViewSharedAcrossViewers(t *testing.T) {
	now := time.Unix(2000, 0)
	lots := []Lot{
		{
			MatchID:    42,
			LotNo:      1,
			Grid:       venue.Grid{Width: 4, Height: 4},
			StartPrice: 100,
			FirstRound: 1,
		},
	}
	st := &state{
		match: &match.Match{
			ID:       42,
			PublicID: match.PublicID(uuid.New()),
			Mode:     "ranked:dock",
			Status:   match.StatusPlaying,
			Phase:    PhaseBidding,
			Round:    2,
			Version:  5,
		},
		auction: Match{
			MatchID:  42,
			LotCount: 1,
			Lot:      1,
			Host:     venue.HostSteady,
			Hype:     hypeStart,
			Venue: Snapshot{
				Code:        "dock",
				Name:        "码头",
				BidCurrency: "chip",
				Auction:     venue.AuctionRule{Rounds: 3, RoundSeconds: 5, StartPrice: 100},
				Consumables: venue.ConsumableRule{Ranked: venue.ConsumableLimit{MaxPerMatch: 2}},
			},
		},
		lots: lots,
		lot:  &lots[0],
		players: []Player{
			{MatchID: 42, Seat: 1, UserID: 101, Carry: 5000, Bid: 300},
			{MatchID: 42, Seat: 2, UserID: 102, Carry: 4000, Spent: 500, Bid: 200},
			{MatchID: 42, Seat: 3, UserID: 0, Carry: 5000, Bid: 250},
		},
		submitted: map[int16]bool{1: true},
		bids: []Bid{
			{MatchID: 42, LotNo: 1, Round: 1, Seat: 1, Amount: 300},
			{MatchID: 42, LotNo: 1, Round: 1, Seat: 2, Amount: 200},
		},
		hints: []HostHint{{MatchID: 42, LotNo: 1, Round: 1, Kind: HostHintBest, Quality: 3, Truthful: true}},
		entry: [][]reward.Line{{}, {{ItemID: 9, Amount: 1}}, {}},
	}
	items := []DepotItem{
		{MatchID: 42, LotNo: 1, ItemID: 1, X: 0, Y: 0, Width: 2, Height: 1, OutlineRound: 1, ScanOrder: 1, ScanMs: 500},
	}
	uses := []Use{
		{MatchID: 42, LotNo: 1, Round: 1, Seat: 1, ItemID: 77, Name: "放大镜", Effect: "reveal_quality", CreatedAt: now},
	}

	pub := st.publicView(items, uses)
	if pub.Venue.RoundSeconds != 5 {
		t.Fatalf("round duration = %d", pub.Venue.RoundSeconds)
	}
	v1 := st.playerView(101, pub, uses)
	v2 := st.playerView(102, pub, uses)
	if v1.MatchID != st.match.PublicID || v2.MatchID != st.match.PublicID {
		t.Fatal("auction updates must use the same public ID for all players")
	}
	if !reflect.DeepEqual(v1, st.view(101, items, uses)) {
		t.Fatalf("playerView(101) differs from view(101)")
	}
	if !reflect.DeepEqual(v2, st.view(102, items, uses)) {
		t.Fatalf("playerView(102) differs from view(102)")
	}
	if st.playerView(999, pub, uses) != nil {
		t.Fatalf("expected nil view for non-participant")
	}

	// 验证各自私有视图字段完全隔离
	if !v1.Self.Submitted || v1.Self.CanBid || len(v1.Self.Uses) != 1 || v1.Self.UsesLeft != 1 {
		t.Fatalf("unexpected v1.Self: %+v", v1.Self)
	}
	if v2.Self.Submitted || !v2.Self.CanBid || len(v2.Self.Uses) != 0 || v2.Self.UsesLeft != 2 || len(v2.Self.EntryCost) != 1 {
		t.Fatalf("unexpected v2.Self: %+v", v2.Self)
	}
}

// TestStateLotCacheAndScanDuration 验证 currentLotItems / currentLotHints / lotScanDuration 命中缓存时不触发数据库查询
func TestStateLotCacheAndScanDuration(t *testing.T) {
	lots := []Lot{{MatchID: 7, LotNo: 2}}
	cachedItems := []DepotItem{
		{MatchID: 7, LotNo: 2, ItemID: 1, ScanMs: 400},
		{MatchID: 7, LotNo: 2, ItemID: 2, ScanMs: 650},
	}
	cachedHints := []HostHint{
		{MatchID: 7, LotNo: 2, Round: 4, Kind: HostHintBest, Quality: 4},
	}
	st := &state{
		match:      &match.Match{ID: 7},
		lots:       lots,
		lot:        &lots[0],
		lotItemsNo: 2,
		lotItems:   cachedItems,
		lotHintsNo: 2,
		lotHints:   cachedHints,
	}

	// 传入 nil tx 若触发 DB 查询会直接 panic, 以此证明完全命中内存缓存
	items, err := st.currentLotItems(nil)
	if err != nil || !reflect.DeepEqual(items, cachedItems) {
		t.Fatalf("currentLotItems() = (%+v, %v), want cached items", items, err)
	}
	hints, err := st.currentLotHints(nil)
	if err != nil || !reflect.DeepEqual(hints, cachedHints) {
		t.Fatalf("currentLotHints() = (%+v, %v), want cached hints", hints, err)
	}
	dur, err := st.lotScanDuration(nil)
	if err != nil || dur != 1050*time.Millisecond {
		t.Fatalf("lotScanDuration() = (%v, %v), want 1050ms", dur, err)
	}
}

func TestPhaseAfterLot(t *testing.T) {
	settledAt := time.UnixMilli(123456)
	for _, tc := range []struct {
		name                    string
		lot, count, gap, scanMs int32
		wait                    time.Duration
		finish                  bool
	}{
		{"between lots", 2, 3, 2, 1050, 3050 * time.Millisecond, false},
		{"no gap", 1, 2, 0, 1050, 1050 * time.Millisecond, false},
		{"no scan or gap", 1, 2, 0, 0, 0, false},
		{"last lot", 3, 3, 2, 1050, 0, true},
		{"only lot", 1, 1, 2, 1050, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := state{
				auction: Match{Lot: tc.lot, LotCount: tc.count, Venue: Snapshot{GapSeconds: tc.gap}},
				lot:     &Lot{LotNo: tc.lot, SettledAt: &settledAt},
			}
			// 最后一件不能依赖扫描时长查询。
			want := match.Phase{Round: 7, Finish: tc.finish}
			if !tc.finish {
				st.lotItemsNo = tc.lot
				st.lotItems = []DepotItem{{ScanMs: tc.scanMs}}
				want.Name, want.EndsAt = PhaseReveal, settledAt.Add(tc.wait)
			}
			if got, err := st.phaseAfterLot(nil, 7); err != nil || *got != want {
				t.Fatalf("phaseAfterLot() = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

// TestAfkUsersFromFinals 验证排位挂机判定直接复用 finals 聚合结果, 提交 0 元不加价不算挂机, 练习局/非排位/人机忽略
func TestAfkUsersFromFinals(t *testing.T) {
	st := &state{
		match: &match.Match{ID: 9, Mode: venue.ModeRanked + ":dock"},
		players: []Player{
			{Seat: 1, UserID: 101},
			{Seat: 2, UserID: 102},
			{Seat: 3, UserID: 103, IsPractice: true},
			{Seat: 4, UserID: 0},
		},
	}
	finals := []lotSeatBid{
		{LotNo: 1, Seat: 1, Amount: 0},
	}
	if got := st.afkUsers(finals); !reflect.DeepEqual(got, []uint64{102}) {
		t.Fatalf("afkUsers(ranked) = %v, want [102]", got)
	}

	st.match.Mode = venue.ModePve + ":dock"
	if got := st.afkUsers(finals); len(got) != 0 {
		t.Fatalf("afkUsers(pve) = %v, want empty", got)
	}
}

// TestSaveBotsBatchedSQL 验证 saveBots 合并批量写入 auction_bids, 且每个变动机器人仅生成一条合并字段的 UPDATE
func TestSaveBotsBatchedSQL(t *testing.T) {
	tx, err := gorm.Open(postgres.New(postgres.Config{Conn: noopConnPool{}, PreferSimpleProtocol: true}), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatalf("open dry-run gorm failed: %v", err)
	}

	var sqls []string
	record := func(db *gorm.DB) {
		if db.Statement != nil && db.Statement.SQL.Len() > 0 {
			sqls = append(sqls, db.Statement.SQL.String())
		}
	}
	if err := tx.Callback().Create().After("gorm:create").Register("test:record_create", record); err != nil {
		t.Fatalf("register create callback failed: %v", err)
	}
	if err := tx.Callback().Update().After("gorm:update").Register("test:record_update", record); err != nil {
		t.Fatalf("register update callback failed: %v", err)
	}
	tx = tx.WithContext(context.Background())

	now := time.Unix(3000, 0)
	lots := []Lot{{MatchID: 10, LotNo: 1}}
	st := &state{
		match: &match.Match{ID: 10},
		lots:  lots,
		lot:   &lots[0],
		players: []Player{
			{ID: 1, MatchID: 10, Seat: 1, UserID: 101},
			{ID: 2, MatchID: 10, Seat: 2, UserID: 0, Estimate: 500, Bid: 0},   // estimate + bid 同时变 -> 1 条合并 UPDATE
			{ID: 3, MatchID: 10, Seat: 3, UserID: 0, Estimate: 600, Bid: 100}, // 仅 estimate 变 -> 1 条仅 estimate UPDATE
			{ID: 4, MatchID: 10, Seat: 4, UserID: 0, Estimate: 700, Bid: 200}, // 仅 bid 变 -> 1 条仅 bid/bid_at UPDATE
			{ID: 5, MatchID: 10, Seat: 5, UserID: 0, Estimate: 800, Bid: 200}, // 无变化 -> 0 条 UPDATE
		},
	}
	s := &warehouse{
		Seats: []seat{
			{Seat: 1, Human: true},
			{Seat: 2, Estimate: 900, Bid: 400, BidAt: now},
			{Seat: 3, Estimate: 650, Bid: 100},
			{Seat: 4, Estimate: 700, Bid: 450, BidAt: now},
			{Seat: 5, Estimate: 800, Bid: 200},
		},
	}
	res := &roundResult{
		Round: 2,
		Bots: []botBid{
			{Seat: 2, Amount: 400},
			{Seat: 3, Amount: 0},
			{Seat: 4, Amount: 450},
		},
	}

	if err := st.saveBots(tx, s, res); err != nil {
		t.Fatalf("saveBots failed: %v", err)
	}

	// 1 条批量 INSERT + 3 条单机器人合并 UPDATE = 4 条 SQL (原实现为 3 INSERT + 4 UPDATE = 7 条)
	if len(sqls) != 4 {
		t.Fatalf("expected 4 SQL statements (1 batch insert + 3 merged updates), got %d:\n%s", len(sqls), strings.Join(sqls, "\n"))
	}
	if !strings.HasPrefix(sqls[0], `INSERT INTO "auction_bids"`) || strings.Count(sqls[0], "),(") != 2 {
		t.Fatalf("expected 3-row batched INSERT INTO auction_bids, got: %s", sqls[0])
	}
	if !strings.Contains(sqls[1], `"estimate"=`) || !strings.Contains(sqls[1], `"bid"=`) || !strings.Contains(sqls[1], `"bid_at"=`) {
		t.Fatalf("seat 2 update should merge estimate, bid, bid_at: %s", sqls[1])
	}
	if !strings.Contains(sqls[2], `"estimate"=`) || strings.Contains(sqls[2], `"bid"=`) {
		t.Fatalf("seat 3 update should only touch estimate: %s", sqls[2])
	}
	if strings.Contains(sqls[3], `"estimate"=`) || !strings.Contains(sqls[3], `"bid"=`) || !strings.Contains(sqls[3], `"bid_at"=`) {
		t.Fatalf("seat 4 update should only touch bid and bid_at: %s", sqls[3])
	}
	if st.players[1].Estimate != 900 || st.players[1].Bid != 400 || st.players[1].BidAt == nil {
		t.Fatalf("seat 2 in-memory state not updated: %+v", st.players[1])
	}
	if st.players[2].Estimate != 650 || st.players[2].Bid != 100 {
		t.Fatalf("seat 3 in-memory state unexpected: %+v", st.players[2])
	}
	if st.players[3].Bid != 450 || st.players[3].BidAt == nil {
		t.Fatalf("seat 4 in-memory state not updated: %+v", st.players[3])
	}
}

func TestAuctionRankReadOnly(t *testing.T) {
	tx, err := gorm.Open(postgres.New(postgres.Config{Conn: noopConnPool{}, PreferSimpleProtocol: true}), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	player := Player{MatchID: 9, Seat: 1, UserID: 10, Rank: 2}
	insert := tx.ToSQL(func(q *gorm.DB) *gorm.DB { return q.Create(&player) })
	if strings.Contains(insert, "rank") {
		t.Fatalf("unexpected rank in auction insert: %s", insert)
	}
	query := tx.ToSQL(func(q *gorm.DB) *gorm.DB { return playersWithRank(q).Find(&[]Player{}) })
	for _, part := range []string{"mp.rank", "mp.match_id = auction_players.match_id", "mp.seat = auction_players.seat"} {
		if !strings.Contains(query, part) {
			t.Fatalf("missing %q: %s", part, query)
		}
	}
}
