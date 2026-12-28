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
	"crypto/rand"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"github.com/redis/go-redis/v9"
)

type ticket struct {
	RequestID string `json:"request_id" jsonschema:"本密钥下唯一的开局编号，1 到 64 个英文字母、数字、连字符或下划线"`
}

type startInput struct {
	PracticePolicy string `json:"practice_policy,omitempty" jsonschema:"allow、practice_only 或 reward_only，排位仅允许 allow"`
	ticket
	Venue string `json:"venue" jsonschema:"地图代码"`
	Mode  string `json:"mode" jsonschema:"pve 或 ranked"`
}

type bidInput struct {
	ticket
	Round  int32 `json:"round" jsonschema:"仓库当前轮次，不能使用 lot_round"`
	Amount int64 `json:"amount" jsonschema:"最小货币单位，0 表示不加价"`
}

type waitInput struct {
	UntilBid bool `json:"until_bid,omitempty" jsonschema:"跳过不能出价的中间阶段，直到可出价、终局或超时"`
	Compact  bool `json:"compact,omitempty" jsonschema:"超时且版本不变时省略重复快照"`
	ticket
	AfterVersion int64 `json:"after_version"`
}

type actions struct {
	CanUseItem  bool   `json:"can_use_item" jsonschema:"仅表示本轮权限，具体库存和道具效果仍需核对"`
	ItemBlocked string `json:"item_blocked,omitempty"`
	CanBid      bool   `json:"can_bid"`
	MinBid      int64  `json:"min_bid"`
	MaxBid      int64  `json:"max_bid"`
	CanHold     bool   `json:"can_hold"`
}

type game struct {
	Unchanged   bool                   `json:"unchanged,omitempty"`
	DeadlineMS  int64                  `json:"deadline_ms,omitempty" jsonschema:"当前阶段截止时间，Unix 毫秒"`
	Reason      string                 `json:"reason,omitempty"`
	RequestID   string                 `json:"request_id"`
	Status      string                 `json:"status"`
	Queue       *match.QueueStatus     `json:"queue,omitempty"`
	MatchID     string                 `json:"match_id,omitempty"`
	Version     int64                  `json:"version"`
	Phase       string                 `json:"phase,omitempty"`
	Round       int32                  `json:"round,omitempty"`
	LotRound    int32                  `json:"lot_round,omitempty"`
	LotCount    int32                  `json:"lot_count,omitempty"`
	RemainingMS int64                  `json:"remaining_ms"`
	Mode        string                 `json:"mode,omitempty"`
	Actions     actions                `json:"actions"`
	Self        *auction.SelfView      `json:"self,omitempty"`
	Lot         *auction.LotView       `json:"lot,omitempty"`
	Host        *auction.HostView      `json:"host,omitempty"`
	Result      *auction.WarehouseView `json:"result,omitempty"`
}

var requestPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (c caller) allowed(code string) bool {
	kind, mapCode, ok := strings.Cut(code, ":")
	return ok && c.token.Allows(c.cfg, kind) && c.token.AllowsVenue(c.cfg, mapCode)
}

func (c caller) current(ctx context.Context, in ticket) (*match.Match, error) {
	if !requestPattern.MatchString(in.RequestID) {
		return nil, fault.Invalid("无效的 request_id")
	}
	m, err := match.AgentMatch(ctx, c.token, in.RequestID)
	if err != nil {
		return nil, err
	}
	if m != nil && !c.allowed(m.Mode) {
		return nil, fault.Forbidden("该模式或地图已关闭")
	}
	return m, nil
}

func startMatch(ctx context.Context, c caller, in startInput) (game, error) {
	if in.PracticePolicy == "allow" {
		in.PracticePolicy = ""
	}
	if in.PracticePolicy != "" && (in.Mode != "pve" || in.PracticePolicy != "practice_only" && in.PracticePolicy != "reward_only") {
		return game{}, fault.Invalid("无效的练习条件")
	}
	code := in.Mode + ":" + in.Venue
	if !c.token.Allows(c.cfg, in.Mode) || !c.allowed(code) || len(code) > 32 || in.Venue == "" || strings.Contains(in.Venue, ":") {
		return game{}, fault.Forbidden("未授权该模式或地图")
	}
	m, err := c.current(ctx, in.ticket)
	if err != nil {
		return game{}, err
	}
	if m != nil {
		if m.Mode != code {
			return game{}, fault.Conflict("该 request_id 已用于其他对局")
		}
		return readGame(ctx, c, in.ticket, m)
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("match:join", c.token.UserID), ratelimit.PerMinute(30)); !ok {
		return game{}, fault.TooFrequent("匹配过于频繁")
	}
	from := match.Origin{Device: c.token.Device, IP: c.ip, Agent: &match.AgentTicket{PracticePolicy: in.PracticePolicy, TokenID: c.token.ID, RequestID: in.RequestID}}
	if _, err := match.Join(ctx, c.token.UserID, code, from); err != nil {
		return game{}, err
	}
	return getMatch(ctx, c, in.ticket)
}

func getMatch(ctx context.Context, c caller, in ticket) (game, error) {
	m, err := c.current(ctx, in)
	if err != nil {
		return game{}, err
	}
	return readGame(ctx, c, in, m)
}

func readGame(ctx context.Context, c caller, in ticket, m *match.Match) (game, error) {
	if m == nil {
		q, err := match.AgentQueue(ctx, c.token, in.RequestID, false)
		if err != nil {
			return game{}, err
		}
		if q != nil {
			if !c.allowed(q.Mode) {
				return game{}, fault.Forbidden("该模式或地图已关闭")
			}
			return game{Status: "queued", RequestID: in.RequestID, Queue: q}, nil
		}
		// Redis 取出队列到组局事务提交之间可能暂时查不到，重查同一个请求即可。
		status, reason, err := match.AgentOutcome(ctx, &match.AgentTicket{TokenID: c.token.ID, RequestID: in.RequestID})
		if err != nil {
			return game{}, err
		}
		if status == "" {
			req, err := match.CurrentAgentRequest(ctx, c.token)
			if err != nil {
				return game{}, err
			}
			status = "not_found"
			if req == in.RequestID {
				status = "forming"
			}
		}
		return game{Status: status, Reason: reason, RequestID: in.RequestID}, nil
	}
	view, err := auction.QueryAuction(ctx, c.token.UserID, m.PublicID)
	if err != nil {
		return game{}, err
	}
	return observe(in, view, time.Now(), c.token.UseItems), nil
}

// observe 只接受玩家视角，省去已开过的货仓和无关的道具信息。
func observe(in ticket, v *auction.AuctionView, now time.Time, allowItems bool) game {
	out := game{RequestID: in.RequestID, MatchID: v.MatchID.String(), Status: v.Status, Phase: v.Phase, Mode: v.Mode, Round: v.Round, Version: v.Version, LotRound: v.LotRound, LotCount: v.LotCount, Self: &v.Self, Host: v.Host, Result: v.Warehouse}
	if v.PhaseEndsAt != nil {
		out.DeadlineMS = v.PhaseEndsAt.UnixMilli()
		out.RemainingMS = max(0, v.PhaseEndsAt.Sub(now).Milliseconds())
	}
	if v.Lot > 0 && int(v.Lot) <= len(v.Lots) {
		lot := v.Lots[v.Lot-1]
		// 开箱明细由网页展示，智能体仅需成交摘要。
		lot.Pieces = nil
		lot.Seats = nil
		lot.ScanFrom = nil
		if lot.Outcome != "" {
			lot.Footprints = nil
			lot.Bids = nil
		}
		out.Lot = &lot
		if v.Self.CanBid && out.RemainingMS > 0 && v.Warehouse == nil {
			out.Actions = actions{CanBid: true, CanHold: true, MinBid: max(lot.StartPrice, v.Self.Bid), MaxBid: v.Self.Remaining}
		}
		switch {
		case !allowItems:
			out.Actions.ItemBlocked = "not_authorized"
		case v.Warehouse != nil || v.Status != match.StatusPlaying || v.Phase != auction.PhaseBidding || out.RemainingMS <= 0:
			out.Actions.ItemBlocked = "not_bidding"
		case v.Self.IsPractice:
			out.Actions.ItemBlocked = "practice"
		case v.Self.UsesLeft <= 0:
			out.Actions.ItemBlocked = "no_uses_left"
		case len(lot.Contenders) > 0 && !slices.Contains(lot.Contenders, v.Self.Seat):
			out.Actions.ItemBlocked = "not_contender"
		default:
			out.Actions.CanUseItem = true
		}
	}
	return out
}

func placeBid(ctx context.Context, c caller, in bidInput) (game, error) {
	if in.Amount < 0 || in.Round < 1 {
		return game{}, fault.Invalid(fault.InvalidParams)
	}
	m, err := c.current(ctx, in.ticket)
	if err != nil {
		return game{}, err
	}
	if m == nil {
		return game{}, fault.NotFound(match.MatchNotFound)
	}
	v, err := auction.PlaceBid(ctx, c.token.UserID, &auction.BidRequest{AgentTokenID: c.token.ID, MatchID: m.PublicID, Round: in.Round, Amount: in.Amount})
	if err != nil {
		return game{}, err
	}
	return observe(in.ticket, v, time.Now(), c.token.UseItems), nil
}

func cancelQueue(ctx context.Context, c caller, in ticket) (game, error) {
	if !requestPattern.MatchString(in.RequestID) {
		return game{}, fault.Invalid(fault.InvalidParams)
	}
	if _, err := match.AgentQueue(ctx, c.token, in.RequestID, true); err != nil {
		return game{}, err
	}
	return getMatch(ctx, c, in)
}

// 到期后的旧请求不能释放新请求持有的锁。
var releaseWait = redis.NewScript(`
if redis.call('GET',KEYS[1]) == ARGV[1] then return redis.call('DEL',KEYS[1]) end
return 0
`)

func waitForUpdate(ctx context.Context, c caller, in waitInput) (game, error) {
	if in.AfterVersion < 0 {
		return game{}, fault.Invalid(fault.InvalidParams)
	}
	end := time.Now().Add(15 * time.Second)
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("mcp:wait", c.token.UserID), ratelimit.PerSecond(1)); !ok {
		return game{}, fault.TooFrequent("请等待上一次请求结束")
	}
	key := ratelimit.UserKey("mcp:waiting", c.token.UserID)
	owner := rand.Text()
	acquired, err := db.Redis.SetNX(ctx, key, owner, 20*time.Second).Result()
	if err != nil {
		return game{}, err
	}
	if !acquired {
		return game{}, fault.TooFrequent("已有等待中的请求")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		releaseWait.Run(cleanup, db.Redis, []string{key}, owner)
	}()
	sub := db.Redis.Subscribe(ctx, match.AgentEvents(c.token.ID))
	defer sub.Close()
	changes := sub.Channel()
	seen := in.AfterVersion
	checked := !in.UntilBid
	timer := time.NewTimer(time.Until(end))
	defer timer.Stop()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		m, err := c.current(ctx, in.ticket)
		if err != nil {
			return game{}, err
		}
		expired := !time.Now().Before(end)
		if m != nil {
			terminal := m.Status != match.StatusPlaying || m.ReleasedAt != nil
			if expired && in.Compact && !terminal && m.Version == in.AfterVersion && checked && seen == m.Version {
				return game{RequestID: in.RequestID, Status: m.Status, Version: m.Version, Unchanged: true}, nil
			}
			if terminal || expired || !checked || seen != m.Version {
				g, err := readGame(ctx, c, in.ticket, m)
				if err != nil || terminal || expired || !in.UntilBid || g.Actions.CanBid || g.Result != nil || g.Status != match.StatusPlaying {
					return g, err
				}
				checked, seen = true, g.Version
			}
		} else {
			g, err := readGame(ctx, c, in.ticket, nil)
			if expired || err != nil || g.Queue == nil || in.AfterVersion != 0 {
				return g, err
			}
		}
		select {
		case <-ctx.Done():
			return game{}, ctx.Err()
		case _, open := <-changes:
			if !open {
				changes = nil
			}
		case <-timer.C:
		case <-ticker.C:
		}
		tx := db.DB(ctx)
		c.cfg, err = settings.Agent.Load(tx)
		if err != nil {
			return game{}, err
		}
		if !c.cfg.Enabled {
			return game{}, fault.Forbidden(agent.Disabled)
		}
		c.token, err = agent.Active(tx, c.token.ID, c.token.UserID)
		if err != nil {
			return game{}, err
		}
	}
}
