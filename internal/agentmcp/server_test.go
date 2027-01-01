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

package agentmcp

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/skills"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/checkin"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestNoItemsByDefault(t *testing.T) {
	c := caller{token: &agent.Token{Ranked: true}}
	if _, err := listItems(t.Context(), c, ticket{}); err == nil || err.Error() != "密钥未授权使用道具" {
		t.Fatal(err)
	}
	if _, err := useItem(t.Context(), c, itemInput{}); err == nil || err.Error() != "密钥未授权使用道具" {
		t.Fatal(err)
	}
}

func TestForwarded(t *testing.T) {
	for _, tc := range []struct {
		peer, client string
		want         bool
	}{
		{"127.0.0.1:9000", "", false}, {"127.0.0.1:9000", "192.0.2.1", true}, {"192.0.2.2:9000", "192.0.2.1", false}, {"127.0.0.1:9000", "127.0.0.1", false},
	} {
		c, r := gin.CreateTestContext(httptest.NewRecorder())
		if err := r.SetTrustedProxies([]string{"127.0.0.1"}); err != nil {
			t.Fatal(err)
		}
		c.Request = httptest.NewRequest("POST", "https://game.example/mcp", nil)
		c.Request.RemoteAddr = tc.peer
		c.Request.Header.Set("X-Forwarded-For", tc.client)
		if forwarded(c) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestMCPTools(t *testing.T) {
	s := newServer()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var recorded []string
	var fields map[string]string
	log := func(_ context.Context, action string, detail map[string]string) {
		recorded = append(recorded, action)
		fields = detail
	}
	call := func(body string) string {
		r := httptest.NewRequest("POST", "https://game.example/mcp", strings.NewReader(body))
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		user := caller{token: &agent.Token{}, cfg: &settings.AgentSettings{Enabled: true}, log: log}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, user)))
		if w.Code != 200 {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	resource := call(`{"id":3,"jsonrpc":"2.0","method":"resources/read","params":{"uri":"blindcrate://skills/blindcrate/SKILL.md"}}`)
	if !strings.Contains(resource, "name: blindcrate") {
		t.Fatal(resource)
	}
	var list struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	raw := call(`{"id":1,"jsonrpc":"2.0","method":"tools/list","params":{}}`)
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list.Result.Tools) != 27 {
		t.Fatal(err, raw)
	}
	registered := map[string]bool{}
	for _, a := range audit.Actions() {
		registered[a.Code] = true
	}
	for _, tool := range list.Result.Tools {
		if !registered["mcp."+tool.Name] {
			t.Errorf("missing audit action for %s", tool.Name)
		}
		if strings.Contains(tool.Name, "settings") {
			t.Errorf("unexpected settings tool %s", tool.Name)
		}
		if tool.Name == "get_player" {
			output, err := json.Marshal(tool.OutputSchema)
			if !strings.Contains(string(output), "keep_one_collectible") || !strings.Contains(string(output), "game_settings_version") {
				t.Fatal(string(output))
			}
			if err != nil || !strings.Contains(string(output), `"venues"`) || !strings.Contains(string(output), `"mode"`) || !strings.Contains(string(output), `"values"`) {
				t.Fatalf("missing map policy: %s", output)
			}
		}
		schema, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(string(schema), "keep_one_collectible") {
			t.Errorf("%s exposes player protection as input", tool.Name)
		}
		if tool.Name == "sell_collectibles" && (!strings.Contains(string(schema), "game_settings_version") || !strings.Contains(string(schema), "fee_rate")) {
			t.Fatal(string(schema))
		}
		if tool.OutputSchema == nil || needsTicket(tool.Name) && !strings.Contains(string(schema), "request_id") {
			t.Fatalf("%s: %s", tool.Name, schema)
		}
	}
	if len(recorded) != 0 {
		t.Fatal("protocol discovery recorded as a tool")
	}
	capabilities := call(`{"id":4,"jsonrpc":"2.0","method":"tools/call","params":{"name":"get_capabilities","arguments":{}}}`)
	if !strings.Contains(capabilities, `"ranked":false`) || len(recorded) != 1 || recorded[0] != "mcp.get_capabilities" || fields["result"] != "success" {
		t.Fatal(capabilities, recorded, fields)
	}
	reply := call(`{"id":2,"jsonrpc":"2.0","method":"tools/call","params":{"name":"start_match","arguments":{"request_id":"abc","venue":"dock","mode":"ranked"}}}`)
	if !strings.Contains(reply, "未授权") || !strings.Contains(reply, `"isError":true`) || !strings.Contains(reply, `"code":"FORBIDDEN"`) {
		t.Fatal(reply)
	}
	if len(recorded) != 2 || recorded[1] != "mcp.start_match" || fields["result"] != "failed" || fields["error_code"] != "FORBIDDEN" || fields["request_id"] != "abc" || fields["venue"] != "dock" {
		t.Fatal(recorded, fields)
	}
	for _, name := range []string{"list_collectibles", "sell_collectibles", "list_shop", "buy_shop_item", "list_missions", "claim_mission", "claim_all_missions", "get_checkin", "checkin", "list_mail_rewards", "claim_mail", "claim_all_mail"} {
		args := "{}"
		if name == "sell_collectibles" {
			args = `{"request_id":"sell_1","game_settings_version":0,"fee_rate":200,"items":[{"item_id":1,"quantity":1,"sell_price":10,"sell_currency":"coin"}]}`
		}
		if name == "buy_shop_item" {
			args = `{"request_id":"buy_1","code":"daily","version":"2026-01-01T00:00:00Z","unit_price":[],"quantity":1}`
		}
		if name == "claim_mail" {
			args = `{"mail_id":1}`
		}
		if name == "claim_mission" {
			args = `{"code":"daily_1"}`
		}
		reply := call(`{"id":5,"jsonrpc":"2.0","method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`)
		if !strings.Contains(reply, "FORBIDDEN") || recorded[len(recorded)-1] != "mcp."+name || fields["result"] != "failed" || name == "claim_mission" && fields["mission_code"] != "daily_1" {
			t.Fatal(reply, fields)
		}
	}
}

func TestAuditFieldAllowlist(t *testing.T) {
	secret := "bc_" + strings.Repeat("A", 43)
	fields := gameAudit(bidInput{ticket: ticket{RequestID: secret}, Round: 3, Amount: 5600}, game{MatchID: "public_id", Status: "playing", Reason: secret})
	if len(fields) != 4 || fields["match_id"] != "public_id" || fields["amount"] != "5600" || fields["round"] != "3" || fields["match_status"] != "playing" {
		t.Fatal(fields)
	}
	fields = gameAudit(itemInput{ticket: ticket{RequestID: "game-1"}, ItemID: 9007199254740993, Round: 1}, game{})
	if fields["item_id"] != "9007199254740993" || fields["request_id"] != "game-1" {
		t.Fatal(fields)
	}
}

func TestOrigin(t *testing.T) {
	r := httptest.NewRequest("POST", "https://game.example/mcp", nil)
	if !validOrigin(r, false) {
		t.Fatal("native client")
	}
	r.Header.Set("Origin", "https://other.example")
	if validOrigin(r, false) {
		t.Fatal("foreign origin")
	}
	r.Header.Set("Origin", "https://game.example")
	if !validOrigin(r, false) {
		t.Fatal("same origin")
	}
	r.Host = "localhost:8000"
	r.Header.Set("X-Forwarded-Host", "game.example")
	if validOrigin(r, true) {
		t.Fatal("missing browser context")
	}
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if validOrigin(r, false) || !validOrigin(r, true) {
		t.Fatal("proxy trust")
	}
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if validOrigin(r, true) {
		t.Fatal("cross site")
	}
	r.Header.Add("Origin", "null")
	if validOrigin(r, false) {
		t.Fatal("ambiguous origin")
	}
}

func TestAutomationOnlyKey(t *testing.T) {
	allow := options.AllowAll[options.Code]()
	token := &agent.Token{UseItems: true, Limits: agent.Limits{DisablePVE: true, ClaimMissions: true, BuyShop: true, History: true, Venues: allow, Items: []uint64{1}, DailyGames: 5, MaxCarry: 30, DailySpend: map[string]int64{"coin": 60}}}
	cfg := &settings.AgentSettings{Enabled: true, PVE: true, Ranked: true, Venues: allow, ClaimMissions: true}
	c := caller{token: token, cfg: cfg}
	grants := token.Capabilities(cfg)
	if grants.VenueMode != options.None || token.AllowsVenue(cfg, "dock") || grants.PVE || grants.Ranked || grants.BuyShop || !grants.ClaimMissions {
		t.Fatal(grants)
	}
	venues, err := listVenues(t.Context(), c, struct{}{})
	if err != nil || len(venues.Venues) != 0 {
		t.Fatal(venues, err)
	}
	p := playerAccess(token.Limits, grants)
	if p.UseItems || p.Limits.History || len(p.Limits.Items) > 0 || p.Limits.Venues.Mode != options.None || p.Limits.DailyGames != 0 || p.Limits.MaxCarry != 0 || p.Limits.BuyShop || !p.Limits.ClaimMissions {
		t.Fatal(p)
	}
	if !token.Limits.BuyShop || token.Limits.Venues.Mode() != options.All || token.Limits.Items[0] != 1 || token.Limits.DailyGames != 5 {
		t.Fatal("modified saved permissions")
	}
	cfg.BuyShop = true
	if p := playerAccess(token.Limits, token.Capabilities(cfg)); !p.Limits.BuyShop || p.Limits.DailySpend["coin"] != 60 {
		t.Fatal(p)
	}
}

func TestModeFilter(t *testing.T) {
	allowed, err := options.NewScope(options.Include, []options.Code{"dock", "yard"})
	if err != nil {
		t.Fatal(err)
	}
	c := caller{token: &agent.Token{Limits: agent.Limits{Venues: options.AllowAll[options.Code]()}}, cfg: &settings.AgentSettings{Enabled: true, PVE: true, Ranked: true, Venues: allowed}}
	row := info(c, venue.VenueView{Code: "yard", PveEnabled: true, RankedEnabled: true})
	if strings.Join(row.Modes, ",") != "pve" || c.allowed("pve:other") || c.allowed("ranked:dock") {
		t.Fatal(row)
	}
}

func TestObserve(t *testing.T) {
	now := time.Now()
	end := now.Add(time.Second)
	v := &auction.AuctionView{PublicView: auction.PublicView{Round: 5, LotRound: 1, Lot: 2, PhaseEndsAt: &end, Lots: []auction.LotView{{StartPrice: 100}, {StartPrice: 500}}}, Self: auction.SelfView{CanBid: true, Remaining: 1200, Bid: 700}}
	g := observe(ticket{"a"}, v, now, false)
	if g.Round != 5 || g.Actions.MinBid != 700 || g.Actions.MaxBid != 1200 || !g.Actions.CanHold || g.RemainingMS != 1000 || g.DeadlineMS != end.UnixMilli() || g.Actions.CanUseItem {
		t.Fatal(g)
	}
	if observe(ticket{"a"}, v, end, true).Actions.CanBid {
		t.Fatal("expired")
	}
}

func TestDiscovery(t *testing.T) {
	s := newServer()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(h)
	defer srv.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if got := session.InitializeResult(); got.ServerInfo.Version != Version || got.ProtocolVersion != "2026-07-28" {
		t.Fatal(got)
	}
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 27 {
		t.Fatal(tools, err)
	}
	files, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var docs strings.Builder
	links := regexp.MustCompile(`\]\(([^)]+)\)`)
	for _, file := range files.Resources {
		body, err := fs.ReadFile(skills.Files, file.Name)
		if err != nil {
			t.Fatal(err)
		}
		docs.Write(body)
		for _, link := range links.FindAllSubmatch(body, -1) {
			if _, err := fs.Stat(skills.Files, path.Join(path.Dir(file.Name), string(link[1]))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tool := range tools.Tools {
		if !strings.Contains(docs.String(), tool.Name) {
			t.Errorf("missing skill instructions for %s", tool.Name)
		}
	}
}

func TestEntryRejection(t *testing.T) {
	err := &match.RejectedError{Code: "INSUFFICIENT_FUNDS", Reason: auction.EntryCostShort}
	result := toolError(err)
	got, ok := result.StructuredContent.(failure)
	if !result.IsError || !ok || got.Code != err.Code || got.Message != err.Reason || got.Retryable {
		t.Fatalf("unexpected entry rejection: %+v", result)
	}
}

func TestItemWindow(t *testing.T) {
	now := time.Now()
	end := now.Add(time.Second)
	v := &auction.AuctionView{PublicView: auction.PublicView{Status: "playing", Phase: auction.PhaseBidding, PhaseEndsAt: &end, Lot: 1, Lots: []auction.LotView{{}}}, Self: auction.SelfView{Seat: 1, UsesLeft: 1, Submitted: true}}
	if !observe(ticket{"a"}, v, now, true).Actions.CanUseItem || observe(ticket{"a"}, v, end, true).Actions.CanUseItem {
		t.Fatal("item window")
	}
	v.Lots[0].Contenders = []int16{2}
	if observe(ticket{"a"}, v, now, true).Actions.CanUseItem {
		t.Fatal("not contender")
	}
}

func needsTicket(name string) bool {
	switch name {
	case "get_match", "place_bid", "start_match", "cancel_matchmaking", "wait_for_update", "use_item", "list_items":
		return true
	}
	return false
}
func TestAggregate(t *testing.T) {
	r := record{Mode: "pve", Summary: auction.Summary{Venue: "dock", BidCurrency: "coin", Rank: 1, Profit: 20, EntryFee: 5, LotCount: 2, WonLots: 1}}
	practice := r
	practice.Summary.IsPractice = true
	second := r
	second.ItemUses = 3
	groups := aggregate([]record{r, second, practice})
	if len(groups) != 2 || groups[0].Net != 30 || groups[0].Uses != 3 || groups[0].LotRate != 0.5 || groups[0].WinRate != 1 {
		t.Fatal(groups)
	}
}

func TestNoAccountHistoryByDefault(t *testing.T) {
	c := caller{token: &agent.Token{}}
	for _, source := range []string{"manual", "all", "agent"} {
		if _, err := c.historyQuery(t.Context(), historyFilter{Source: source}); err == nil {
			t.Fatal(source)
		}
	}
}

func TestHistoryVenueSQL(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=localhost"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode   options.Mode
		values []options.Code
		where  string
	}{
		{options.All, nil, ""},
		{options.None, nil, " WHERE FALSE"},
		{options.Include, []options.Code{"dock"}, " WHERE split_part(matches.mode, ':', 2) IN ($1)"},
		{options.Exclude, []options.Code{"dock", "yard"}, " WHERE split_part(matches.mode, ':', 2) NOT IN ($1,$2)"},
	} {
		scope, err := options.NewScope(tc.mode, tc.values)
		if err != nil {
			t.Fatal(err)
		}
		var rows []historyRow
		stmt := filterVenues(tx.Table("matches"), scope).Find(&rows).Statement
		if stmt.SQL.String() != `SELECT * FROM "matches"`+tc.where || len(stmt.Vars) != len(tc.values) {
			t.Fatalf("%s: %s %v", tc.mode, stmt.SQL.String(), stmt.Vars)
		}
	}
}

func TestAutomationBlockers(t *testing.T) {
	for _, tc := range []struct {
		err               error
		code, next, field string
	}{
		{fault.Forbidden(manualMission), "CAPTCHA_REQUIRED", "handoff", "claim_blocked"},
		{fault.Forbidden(manualShop), "CAPTCHA_REQUIRED", "handoff", "purchase_blocked"},
		{fault.Conflict(match.AgentPurchaseInMatch), "MATCH_IN_PROGRESS", "wait_for_match_end", "purchase_blocked"},
	} {
		blocked := blockedBy(tc.err)
		if blocked.Code != tc.code || blocked.Next != tc.next || blocked.Retryable || *blocked != failureOf(tc.err) {
			t.Fatal(blocked)
		}
		var data, clear any
		if tc.field == "claim_blocked" {
			data, clear = missionList{ClaimBlocked: blocked, Claimable: 1}, missionList{}
		} else {
			data, clear = catalog{PurchaseBlocked: blocked}, catalog{}
		}
		raw, err := json.Marshal(data)
		if err != nil || !strings.Contains(string(raw), tc.field) || !strings.Contains(string(raw), tc.code) {
			t.Fatal(string(raw), err)
		}
		raw, err = json.Marshal(clear)
		if err != nil || strings.Contains(string(raw), tc.field) {
			t.Fatal(string(raw), err)
		}
	}
}

func TestDailyTools(t *testing.T) {
	c := caller{token: &agent.Token{Limits: agent.Limits{Checkin: true, ClaimMail: true, DisablePVE: true}}, cfg: &settings.AgentSettings{Enabled: true, Checkin: true, ClaimMail: true}}
	if c.allowCheckin() != nil || c.allowMail() != nil {
		t.Fatal("daily permissions require no play access")
	}
	if _, err := claimMail(t.Context(), c, mailInput{}); fault.KindOf(err) != fault.KindInvalid {
		t.Fatal(err)
	}
	if _, err := listMailRewards(t.Context(), c, mailPage{AfterID: ^uint64(0)}); fault.KindOf(err) != fault.KindInvalid {
		t.Fatal(err)
	}
	if f := failureOf(fault.Forbidden(manualCheckin)); f.Code != "CAPTCHA_REQUIRED" || f.Next != "handoff" || f.Retryable {
		t.Fatal(f)
	}
	if f := failureOf(fault.Conflict(checkin.AlreadyCheckedIn)); f.Next != "get_checkin" || f.Retryable {
		t.Fatal(f)
	}
	if f := failureOf(fault.Conflict(mailbox.AlreadyClaimed)); f.Next != "list_mail_rewards" || f.Retryable {
		t.Fatal(f)
	}
	if fields := checkinAudit(struct{}{}, &checkin.CheckinResult{Day: 2, Streak: 9}); fields["checkin_day"] != "2" || fields["streak"] != "9" {
		t.Fatal(fields)
	}
	if fields := mailAudit(mailInput{ID: 15}, nil); len(fields) != 1 || fields["mail_id"] != "15" {
		t.Fatal(fields)
	}
	if fields := allMailAudit(struct{}{}, &mailbox.ClaimResult{Claimed: 2, Skipped: 1}); fields["mails_claimed"] != "2" || fields["mails_skipped"] != "1" {
		t.Fatal(fields)
	}
}

func TestMissionTools(t *testing.T) {
	c := caller{token: &agent.Token{Limits: agent.Limits{ClaimMissions: true, DisablePVE: true}}, cfg: &settings.AgentSettings{Enabled: true, ClaimMissions: true}}
	if err := c.allowMissions(); err != nil {
		t.Fatal(err)
	}
	if _, err := claimMission(t.Context(), c, missionInput{Code: "bad code"}); fault.KindOf(err) != fault.KindInvalid {
		t.Fatal(err)
	}
	single := missionAudit(missionInput{Code: "daily_1"}, &mission.ClaimResult{})
	if single["mission_code"] != "daily_1" || single["claimed_count"] != "1" {
		t.Fatal(single)
	}
	if fields := missionAudit(missionInput{Code: "bc_secret"}, nil); len(fields) != 0 {
		t.Fatal(fields)
	}
	if fields := allMissionsAudit(struct{}{}, &mission.ClaimAllResult{ClaimedCount: 3}); fields["claimed_count"] != "3" {
		t.Fatal(fields)
	}
	if f := failureOf(fault.Conflict(mission.AlreadyClaimed)); f.Next != "list_missions" || f.Retryable {
		t.Fatal(f)
	}
	if f := failureOf(fault.Forbidden(manualMission)); f.Next != "handoff" || f.Retryable {
		t.Fatal(f)
	}
}

func TestOldSaleGrantDoesNotExpand(t *testing.T) {
	var limits agent.Limits
	if err := json.Unmarshal([]byte(`{"sell_duplicates":true,"venues":{"mode":"all"}}`), &limits); err != nil || limits.SellCollectibles {
		t.Fatal(limits, err)
	}
}
