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
	"gorm.io/gorm"
	"strconv"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
	"github.com/redis/go-redis/v9"
)

// AgentTicket 由服务端写入队列，随回队保留。密钥明文不进 Redis。
type AgentTicket struct {
	TokenID   uint64 `json:"token_id,string"`
	RequestID string `json:"request_id"`
}

const agentQueueLifetime = 3 * time.Minute
const agentQueuesKey = "blindcrate:matchmaking:agent_deadlines"

// checkAgentEntry 入队和组局都在账号锁内重查，防止等待期间被撤销或重复开局。
func checkAgentEntry(tx *gorm.DB, code string, u queuedUser) error {
	ticket := u.Agent
	kind, _, _ := strings.Cut(code, ":")
	if ticket == nil {
		if kind == "ai" {
			return Reject("仅限智能体参与")
		}
		return nil
	}
	if ticket.RequestID == "" || ticket.TokenID == 0 || time.Since(time.UnixMilli(u.JoinedAt)) >= agentQueueLifetime {
		return Reject("匹配请求已失效")
	}
	cfg, err := AuthorizeAgent(tx, code, ticket.TokenID, u.UserID)
	if err != nil {
		return err
	}
	var n int64
	now := time.Now().In(schedule.Location)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, schedule.Location)
	if err := tx.Model(&Player{}).Where("user_id = ? AND agent_token_id <> 0 AND created_at >= ?", u.UserID, day).Count(&n).Error; err != nil {
		return err
	}
	if n >= int64(cfg.DailyLimit) {
		return Reject("今日智能体对局已达上限")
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
func AuthorizeAgent(tx *gorm.DB, code string, tokenID, userID uint64) (*settings.AgentSettings, error) {
	t, err := agent.Active(tx, tokenID, userID)
	if err != nil {
		if fault.KindOf(err) == fault.KindUnauthorized {
			return nil, Reject(agent.InvalidToken)
		}
		return nil, err
	}
	cfg, err := settings.Agent.Load(tx)
	if err != nil {
		return nil, err
	}
	kind, mapCode, _ := strings.Cut(code, ":")
	if !t.Allows(cfg, kind) || !agent.AllowsVenue(cfg, mapCode) {
		return nil, Reject("未授权该模式或地图")
	}
	return cfg, nil
}

// AgentMatch 只允许发起该次匹配的密钥查询。已释放的对局仍可读取结算。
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
	status, err := QueryMatchmakingStatus(ctx, t.UserID)
	if err != nil || status.Queue == nil {
		return nil, err
	}
	if cancel {
		code := status.Queue.Mode
		left, err := leaveScript.Run(ctx, db.Redis, queueKeys(code), t.UserID, code, origin.MatchID, raw).Int()
		if err != nil {
			return nil, err
		}
		if left == 1 {
			pushQueueCount(ctx, code)
		}
		return nil, nil
	}
	return status.Queue, nil
}

// 没有凑齐四人的专场也必须释放离线智能体的队列，不能影响真人队列。
var expireAgentQueues = redis.NewScript(`
local users=redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, 100)
local changed={}
for _,id in ipairs(users) do
    redis.call('ZREM',KEYS[1],id)
    local mode=redis.call('HGET',KEYS[2],id)
    local raw=redis.call('HGET',KEYS[3],id)
    if mode and raw and cjson.decode(raw).agent then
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
