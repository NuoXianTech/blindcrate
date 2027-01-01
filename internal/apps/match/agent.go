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
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
	"github.com/redis/go-redis/v9"
)

// AgentTicket 由服务端写入队列，随回队保留。密钥明文不进 Redis。
type AgentTicket struct {
	Token          *agent.Token `json:"-"` // 仅在准入事务中填充，不写入队列。
	PracticePolicy string       `json:"practice_policy,omitempty"`
	Mode           string       `json:"mode"`
	TokenID        uint64       `json:"token_id,string"`
	RequestID      string       `json:"request_id"`
}

const agentQueueLifetime = 3 * time.Minute
const agentQueuesKey = "blindcrate:matchmaking:agent_deadlines"

// checkAgentEntry 入队和组局都在账号锁内重查，防止等待期间被撤销或重复开局。
func checkAgentEntry(tx *gorm.DB, code string, u queuedUser) error {
	ticket := u.Agent
	if ticket == nil {
		return nil
	}
	if ticket.Mode != code || ticket.RequestID == "" || ticket.TokenID == 0 || time.Since(time.UnixMilli(u.JoinedAt)) >= agentQueueLifetime {
		return Reject("匹配请求已失效")
	}
	if status, _, err := AgentOutcome(tx.Statement.Context, ticket); err != nil {
		return err
	} else if status != "" {
		return Reject("匹配请求已结束")
	}
	cfg, t, err := AuthorizeAgent(tx, code, ticket.TokenID, u.UserID, 0)
	if err != nil {
		return err
	}
	ticket.Token = t
	n, err := AgentGamesLeft(tx, t, cfg)
	if err != nil {
		return err
	}
	if n <= 0 {
		return &RejectedError{Reason: "今日智能体对局已达上限", Code: "DAILY_LIMIT_REACHED"}
	}
	var used bool
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM match_players WHERE agent_token_id = ? AND agent_request = ?)", ticket.TokenID, ticket.RequestID).Scan(&used).Error; err != nil {
		return err
	}
	if used {
		return Reject("此请求已开局")
	}
	return nil
}

// AuthorizeAgent 在组局或出价获取锁后检查密钥、账号状态和当前管理员设置。
func AuthorizeAgent(tx *gorm.DB, code string, tokenID, userID uint64, itemID uint64) (*settings.AgentSettings, *agent.Token, error) {
	t, err := agent.Active(tx, tokenID, userID)
	if err != nil {
		if fault.KindOf(err) == fault.KindUnauthorized {
			return nil, nil, Reject(agent.InvalidToken)
		}
		return nil, nil, err
	}
	if itemID != 0 && !t.AllowsItem(itemID) {
		return nil, nil, Reject("密钥未授权使用道具")
	}
	cfg, err := settings.Agent.Load(tx)
	if err != nil {
		return nil, nil, err
	}
	kind, mapCode, _ := strings.Cut(code, ":")
	if !t.Allows(cfg, kind) || !t.AllowsVenue(cfg, mapCode) {
		return nil, nil, Reject("未授权该模式或地图")
	}
	return cfg, t, nil
}

// AgentMatch 只允许发起该次匹配的密钥查询。对局结束后仍可读取结算。
func AgentMatch(ctx context.Context, t *agent.Token, request string) (*Match, error) {
	var m Match
	err := db.DB(ctx).Joins("JOIN match_players mp ON mp.match_id = matches.id").
		Where("mp.user_id = ? AND mp.agent_token_id = ? AND mp.agent_request = ?", t.UserID, t.ID, request).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// AgentQueue 取消操作同时比对来源快照，不能移除新排队或玩家自己的排队。
func AgentQueue(ctx context.Context, t *agent.Token, request string, cancel bool) (*QueueStatus, error) {
	raw, err := db.Redis.HGet(ctx, queueOriginsKey, strconv.FormatUint(t.UserID, 10)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var origin queueOrigin
	if err := json.Unmarshal([]byte(raw), &origin); err != nil {
		return nil, err
	}
	if origin.Agent == nil || origin.Agent.TokenID != t.ID || origin.Agent.RequestID != request {
		return nil, nil
	}
	if cancel {
		return nil, cancelAgentTicket(ctx, t.UserID, origin.Agent, raw, "cancelled")
	}
	status, err := QueryMatchmakingStatus(ctx, t.UserID)
	if err != nil || status.Queue == nil || status.Queue.Mode != origin.Agent.Mode {
		return nil, err
	}
	return status.Queue, nil
}

// 和组局、回队共用账号锁。已取出但尚未建局的请求也能写入取消结果。
func cancelAgentTicket(ctx context.Context, uid uint64, ticket *AgentTicket, raw, reason string) error {
	code := ticket.Mode
	var removed bool
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMatchUsers(tx, []uint64{uid}); err != nil {
			return err
		}
		var matched bool
		if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM match_players WHERE agent_token_id = ? AND agent_request = ?)", ticket.TokenID, ticket.RequestID).Scan(&matched).Error; err != nil || matched {
			return err
		}
		n, err := cancelAgentScript.Run(ctx, db.Redis, queueKeys(code), uid, code, raw, reason).Int()
		removed = n == 1
		return err
	})
	if err == nil && removed {
		pushQueueCount(ctx, code)
	}
	return err
}

var cancelAgentScript = redis.NewScript(`
if redis.call('HGET',KEYS[3],ARGV[1]) ~= ARGV[3] then return 0 end
local mode=redis.call('HGET',KEYS[2],ARGV[1])
if mode and mode ~= ARGV[2] then return 0 end
local t=cjson.decode(ARGV[3]).agent
redis.call('SET','blindcrate:agent:result:'..t.token_id..':'..t.request_id,ARGV[4],'EX',900,'NX')
redis.call('PUBLISH','blindcrate:agent:events:'..t.token_id,'changed')
redis.call('HDEL',KEYS[3],ARGV[1])
redis.call('HDEL',KEYS[2],ARGV[1])
redis.call('ZREM',KEYS[1],ARGV[1])
if redis.call('ZCARD',KEYS[1])==0 then redis.call('SREM',KEYS[4],ARGV[2]) end
return 1
`)

// 仅清理超时的智能体排队请求，不影响玩家手动匹配。
var expireAgentQueues = redis.NewScript(`
local users=redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, 100)
local changed={}
for _,id in ipairs(users) do
    redis.call('ZREM',KEYS[1],id)
    local mode=redis.call('HGET',KEYS[2],id)
    local raw=redis.call('HGET',KEYS[3],id)
    if mode and raw and cjson.decode(raw).agent then
        local t=cjson.decode(raw).agent
        redis.call('SET','blindcrate:agent:result:'..t.token_id..':'..t.request_id,'expired','EX',900)
        redis.call('PUBLISH','blindcrate:agent:events:'..t.token_id,'changed')
        local queue=ARGV[2]..mode
        redis.call('ZREM',queue,id)
        redis.call('HDEL',KEYS[2],id)
        redis.call('HDEL',KEYS[3],id)
        if redis.call('ZCARD',queue)==0 then redis.call('SREM',KEYS[4],mode) end
        changed[#changed+1]=mode
    end
end
return changed
`)

// LockAgentPurchase 与建局共用用户锁，避免购买和开局同时通过预算检查。
func LockAgentPurchase(tx *gorm.DB, uid uint64) error {
	if err := lockMatchUsers(tx, []uint64{uid}); err != nil {
		return err
	}
	return CheckAgentPurchase(tx, uid)
}

// CheckAgentPurchase 供商品列表预览。下单时仍须先调用 LockAgentPurchase。
func CheckAgentPurchase(tx *gorm.DB, uid uint64) error {
	state, err := queryUserMatchState(tx, uid)
	if err != nil {
		return err
	}
	if state.Active != 0 {
		return fault.Conflict(AgentPurchaseInMatch)
	}
	return nil
}

func AgentDay() time.Time {
	now := time.Now().In(schedule.Location)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, schedule.Location)
}

func AgentGamesLeft(tx *gorm.DB, t *agent.Token, cfg *settings.AgentSettings) (int64, error) {
	today, err := AgentGamesToday(tx, t.UserID)
	if err != nil {
		return 0, err
	}
	return GamesLeft(tx, t, cfg, today)
}

func GamesLeft(tx *gorm.DB, t *agent.Token, cfg *settings.AgentSettings, today int64) (int64, error) {
	left := max(0, int64(cfg.DailyLimit)-today)
	if t.Limits.DailyGames == 0 {
		return left, nil
	}
	var used int64
	err := tx.Model(&Player{}).Where("user_id = ? AND agent_token_id = ? AND created_at >= ?", t.UserID, t.ID, AgentDay()).Count(&used).Error
	return max(0, min(left, t.Limits.DailyGames-used)), err
}

func AgentGamesToday(tx *gorm.DB, uid uint64) (int64, error) {
	var n int64
	day := AgentDay()
	if err := tx.Model(&Player{}).Where("user_id = ? AND agent_token_id <> 0 AND created_at >= ?", uid, day).Count(&n).Error; err != nil {
		return 0, err
	}

	return n, nil
}

func AgentEvents(id uint64) string { return "blindcrate:agent:events:" + strconv.FormatUint(id, 10) }
func outcomeKey(t *AgentTicket) string {
	return "blindcrate:agent:result:" + strconv.FormatUint(t.TokenID, 10) + ":" + t.RequestID
}

func rejectAgent(ctx context.Context, u queuedUser, reason string) {
	if u.Agent == nil {
		return
	}
	db.Redis.SetNX(ctx, outcomeKey(u.Agent), "rejected:"+reason, 15*time.Minute)
	db.Redis.Publish(ctx, AgentEvents(u.Agent.TokenID), "changed")
}

func AgentOutcome(ctx context.Context, t *AgentTicket) (string, string, error) {
	v, err := db.Redis.Get(ctx, outcomeKey(t)).Result()
	if errors.Is(err, redis.Nil) {
		return "", "", nil
	}
	status, reason, _ := strings.Cut(v, ":")
	return status, reason, err
}

func queuedTicket(ctx context.Context, uid uint64) (*AgentTicket, error) {
	raw, err := db.Redis.HGet(ctx, queueOriginsKey, strconv.FormatUint(uid, 10)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var o queueOrigin
	err = json.Unmarshal([]byte(raw), &o)
	return o.Agent, err
}

// CurrentAgentRequest 不向密钥暴露其他来源的对局。
func CurrentAgentRequest(ctx context.Context, t *agent.Token) (string, error) {
	q, err := queuedTicket(ctx, t.UserID)
	if err != nil {
		return "", err
	}
	if q != nil && q.TokenID == t.ID {
		return q.RequestID, nil
	}
	var req []string
	err = db.DB(ctx).Model(&Player{}).Joins("JOIN matches m ON m.id=match_players.match_id").Where("match_players.user_id=? AND match_players.agent_token_id=? AND m.status=?", t.UserID, t.ID, StatusPlaying).Limit(1).Pluck("agent_request", &req).Error
	if len(req) == 0 {
		return "", err
	}
	return req[0], err
}

// ClearDisabledQueues 只清理仍属于智能体的排队快照，不影响玩家后续手动排队。
func ClearDisabledQueues(ctx context.Context) error {
	cfg, err := settings.Agent.Load(db.DB(ctx))
	if err != nil {
		return err
	}
	ids, err := db.Redis.ZRange(ctx, agentQueuesKey, 0, -1).Result()
	if err != nil {
		return err
	}
	var errs []error
	for len(ids) > 0 {
		n := min(len(ids), 256)
		batch := ids[:n]
		ids = ids[n:]
		raws, err := db.Redis.HMGet(ctx, queueOriginsKey, batch...).Result()
		if err != nil {
			return err
		}
		for i, value := range raws {
			raw, ok := value.(string)
			if !ok {
				continue
			}
			var origin queueOrigin
			if err := json.Unmarshal([]byte(raw), &origin); err != nil {
				errs = append(errs, err)
				continue
			}
			t := origin.Agent
			if t == nil || allowedQueue(cfg, t.Mode) {
				continue
			}
			uid, err := strconv.ParseUint(batch[i], 10, 64)
			if err == nil {
				err = cancelAgentTicket(ctx, uid, t, raw, "rejected:智能体入口、模式或地图已关闭")
			}
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func allowedQueue(cfg *settings.AgentSettings, code string) bool {
	kind, venue, ok := strings.Cut(code, ":")
	return ok && agent.AllowsMode(cfg, kind) && agent.AllowsVenue(cfg, venue)
}

func ClearAgentQueue(ctx context.Context, uid, id uint64) error {
	t, err := queuedTicket(ctx, uid)
	if err != nil || t == nil || t.TokenID != id {
		return err
	}
	_, err = AgentQueue(ctx, &agent.Token{ID: id, UserID: uid}, t.RequestID, true)
	return err
}
