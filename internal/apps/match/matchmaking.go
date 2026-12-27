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
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/ws"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// queueKeys 返回操作某个玩法队列时传给 Lua 脚本的固定键组:
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃队列玩法集合。
func queueKeys(modeCode string) []string {
	return []string{queueKeyPrefix + modeCode, queueUsersKey, queueOriginsKey, queueModesKey}
}

// joinScript 用户不在任何队列中时加入队列, 同时记录匹配版本、来源与活跃玩法集合
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 用户 ID, ARGV[2] 玩法, ARGV[3] 当前毫秒时间戳, ARGV[4] 来源。
// 返回 {0, 加入时间}: 新加入; {1, 加入时间}: 已在同一个队列中; {2, 玩法}: 已在其他队列中。
var joinScript = redis.NewScript(`
local current = redis.call('HGET', KEYS[2], ARGV[1])
if current then
	if current ~= ARGV[2] then
		return {2, current}
	end
	redis.call('SADD', KEYS[4], ARGV[2])
	return {1, redis.call('ZSCORE', KEYS[1], ARGV[1])}
end
redis.call('HSET', KEYS[2], ARGV[1], ARGV[2])
redis.call('ZADD', KEYS[1], ARGV[3], ARGV[1])
redis.call('SADD', KEYS[4], ARGV[2])
if ARGV[4] == '' then
	redis.call('HDEL', KEYS[3], ARGV[1])
else
	redis.call('HSET', KEYS[3], ARGV[1], ARGV[4])
end
return {0, ARGV[3]}
`)

// leaveScript 用户仍在这个队列中时移出, 队列清空时同步移出活跃玩法集合
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 用户 ID, ARGV[2] 玩法, ARGV[3] 可选的匹配版本。
var leaveScript = redis.NewScript(`
if redis.call('HGET', KEYS[2], ARGV[1]) == ARGV[2] then
	if ARGV[3] then
		local raw = redis.call('HGET', KEYS[3], ARGV[1])
		local origin = raw and cjson.decode(raw) or {}
		if (origin.match_id or '0') ~= ARGV[3] then
			return 0
		end
	end
	redis.call('HDEL', KEYS[2], ARGV[1])
	redis.call('HDEL', KEYS[3], ARGV[1])
	redis.call('ZREM', KEYS[1], ARGV[1])
	if redis.call('ZCARD', KEYS[1]) == 0 then
		redis.call('SREM', KEYS[4], ARGV[2])
	end
	return 1
end
return 0
`)

// popScript 按加入顺序挑出可以同局的人: 凑满 ARGV[1] 人时取出; 凑不满时, 最早加入的人等到补位时间后至少有 ARGV[2] 人也取出, 由人机补齐
//
// 同一 IP 或同一设备的人不同局; 最近一起打过的人优先不同局, 最早加入的人等到补位时间(不补位的玩法为立即)后放宽:
// 放宽后能凑满时取凑满的一批, 否则取不放宽、放宽时挑出的人中人多的一批。没有来源的人不受限制, 来源见 queueOrigin。
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 每局最多的真人数, ARGV[2] 开局至少需要的真人数, ARGV[3] 加入时间不晚于它的人可以补位(为空表示不补位),
// ARGV[4] 玩法, ARGV[5] 候选扫描窗口上限(默认 128, 单人玩法固定只扫队首 1 人)。
// 返回 {用户 ID, 加入时间, 入队时的上一局 ID, 来源快照, ...}。回队使用取出时的来源, 不依赖处理期间可能被清理的全局哈希。
const popScriptSource = `
local count = tonumber(ARGV[1])
local least = tonumber(ARGV[2])
local scanLimit = tonumber(ARGV[5]) or 128
if count <= 1 then
	scanLimit = 1
elseif scanLimit < count then
	scanLimit = count
end
local members = redis.call('ZRANGE', KEYS[1], 0, scanLimit - 1, 'WITHSCORES')
if #members == 0 then
	redis.call('SREM', KEYS[4], ARGV[4])
	return {}
end

local origins = {}
local rawOrigins = {}
local function origin(member)
	local o = origins[member]
	if o == nil then
		local raw = redis.call('HGET', KEYS[3], member)
		if raw and raw ~= '' then
			rawOrigins[member] = raw
			local decoded = cjson.decode(raw)
			if type(decoded) == 'table' then
				o = decoded
			else
				o = {}
			end
			if type(o.recent) == 'table' and #o.recent > 0 then
				local set = {}
				for _, r in ipairs(o.recent) do
					set[r] = true
				end
				o._recent = set
			end
		else
			rawOrigins[member] = '{}'
			o = {}
		end
		origins[member] = o
	end
	return o
end

-- 按加入顺序挑人, 用哈希集合做 O(1) 冲突判定; 最早加入的人总会被挑中
local function pick(strict)
	local picked = {}
	local pickedIDs = {}
	local usedIP = {}
	local usedDevice = {}
	local blockedRecent = nil
	if strict then
		blockedRecent = {}
	end
	for i = 1, #members, 2 do
		local m = members[i]
		local o = origin(m)
		local conflict = false
		if type(o.ip) == 'string' and o.ip ~= '' and usedIP[o.ip] then
			conflict = true
		elseif type(o.device) == 'string' and o.device ~= '' and usedDevice[o.device] then
			conflict = true
		elseif strict then
			if blockedRecent[m] then
				conflict = true
			elseif o._recent then
				for k = 1, #pickedIDs do
					if o._recent[pickedIDs[k]] then
						conflict = true
						break
					end
				end
			end
		end
		if not conflict then
			picked[#picked + 1] = i
			if #picked == count then
				break
			end
			pickedIDs[#pickedIDs + 1] = m
			if type(o.ip) == 'string' and o.ip ~= '' then
				usedIP[o.ip] = true
			end
			if type(o.device) == 'string' and o.device ~= '' then
				usedDevice[o.device] = true
			end
			if strict and type(o.recent) == 'table' then
				for _, r in ipairs(o.recent) do
					blockedRecent[r] = true
				end
			end
		end
	end
	return picked
end

local function take(picked)
	local popped = {}
	local zremArgs = {}
	for _, i in ipairs(picked) do
		local m = members[i]
		zremArgs[#zremArgs + 1] = m
		local o = origin(m)
		popped[#popped + 1] = m
		popped[#popped + 1] = members[i + 1]
		popped[#popped + 1] = o.match_id or '0'
		popped[#popped + 1] = rawOrigins[m]
	end
	if #zremArgs > 0 then
		redis.call('ZREM', KEYS[1], unpack(zremArgs))
		local modes = redis.call('HMGET', KEYS[2], unpack(zremArgs))
		local hdelArgs = {}
		for idx = 1, #zremArgs do
			if modes[idx] == ARGV[4] then
				hdelArgs[#hdelArgs + 1] = zremArgs[idx]
			end
		end
		if #hdelArgs > 0 then
			redis.call('HDEL', KEYS[2], unpack(hdelArgs))
		end
	end
	if redis.call('ZCARD', KEYS[1]) == 0 then
		redis.call('SREM', KEYS[4], ARGV[4])
	end
	return popped
end

local strict = pick(true)
if #strict == count then
	return take(strict)
end
if ARGV[3] ~= '' and tonumber(members[2]) > tonumber(ARGV[3]) then
	return {}
end
local relaxed = pick(false)
if #relaxed == count then
	return take(relaxed)
end
if ARGV[3] == '' then
	return {}
end
-- 取人多的一批, 一样多时取不放宽的; 只取不放宽的一批会把和别人最近打过的人留在队列里, 剩下的人可能凑不够开局
local best = strict
if #relaxed > #strict then
	best = relaxed
end
if #best >= least then
	return take(best)
end
return {}
`

var popScript = redis.NewScript(popScriptSource)

// forgetScript 删除已不在任何队列中的用户的来源, 处理完取出的一批人后调用; 放回队列和已重新加入的人保留
//
// KEYS[1] 用户所在的队列, KEYS[2] 来源; ARGV 为用户 ID。
var forgetScript = redis.NewScript(`
for _, member in ipairs(ARGV) do
	if redis.call('HEXISTS', KEYS[1], member) == 0 then
		redis.call('HDEL', KEYS[2], member)
	end
end
return 0
`)

// requeueScript 把取出后没能开局的用户按原来的加入时间放回队列, 已在其他队列中的用户跳过
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 玩法, 之后为 {用户 ID, 加入时间, 来源快照, ...}。
var requeueScript = redis.NewScript(`
local added = false
for i = 2, #ARGV, 3 do
	if redis.call('HSETNX', KEYS[2], ARGV[i], ARGV[1]) == 1 then
		redis.call('ZADD', KEYS[1], ARGV[i + 1], ARGV[i])
		redis.call('HSET', KEYS[3], ARGV[i], ARGV[i + 2])
		added = true
	end
end
if added then
	redis.call('SADD', KEYS[4], ARGV[1])
end
return 0
`)

// dropScript 取出队列中的所有用户并移出活跃玩法集合, 用于玩法已不存在的队列
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合; ARGV[1] 玩法。返回取出的用户 ID。
var dropScript = redis.NewScript(`
local popped = redis.call('ZRANGE', KEYS[1], 0, -1)
for _, member in ipairs(popped) do
	redis.call('ZREM', KEYS[1], member)
	if redis.call('HGET', KEYS[2], member) == ARGV[1] then
		redis.call('HDEL', KEYS[2], member)
		redis.call('HDEL', KEYS[3], member)
	end
end
redis.call('SREM', KEYS[4], ARGV[1])
return popped
`)

// Origin 加入队列时的来源, 用于防串通
type Origin struct {
	IP     string // 客户端 IP
	Device string // 设备标识, 见 deviceCookieName
}

// queueOrigin 存在 queueOriginsKey 中的匹配版本和来源, 只有多人玩法记录防串通信息
type queueOrigin struct {
	MatchID string   `json:"match_id"`         // 入队前最后参与的对局 ID, 字符串避免 Lua JSON 精度丢失
	IP      string   `json:"ip,omitempty"`     // 关闭同 IP 限制时为空
	Device  string   `json:"device,omitempty"` // 没有设备标识时为空
	Recent  []string `json:"recent,omitempty"` // 同一类玩法最近几局中一起打过的真人
}

// queuedUser 从队列中取出的用户
type queuedUser struct {
	UserID   uint64
	JoinedAt int64  // 加入队列的毫秒时间戳
	MatchID  uint64 // 入队前最后参与的对局, 之后变化说明该请求已被其他开局取代
	Origin   string // 取出时的来源 JSON, 回队时原样恢复匹配版本和防串通信息
}

// QueueStatus 排队状态
type QueueStatus struct {
	Mode     string    `json:"mode"`
	JoinedAt time.Time `json:"joined_at"`
	Count    int64     `json:"count"`    // 队列中的人数, 含自己
	Capacity int       `json:"capacity"` // 凑够多少人立即开局, 玩法已不存在时为 0
}

// MatchmakingStatus 用户的匹配状态, 排队和对局最多只有一个
type MatchmakingStatus struct {
	Queue   *QueueStatus `json:"queue"`                                                 // 正在排队的玩法, 没有排队时为空
	MatchID *PublicID    `json:"match_id" swaggertype:"string" extensions:"x-nullable"` // 正在进行中的对局编号, 没有时为 null
}

// MatchmakingFailedMessage MessageMatchmakingFailed 的 data
type MatchmakingFailedMessage struct {
	Mode string `json:"mode"`
}

// QueueUpdatedMessage MessageQueueUpdated 的 data
type QueueUpdatedMessage struct {
	Mode  string `json:"mode"`
	Count int64  `json:"count"` // 队列中的人数, 含自己
}

// MatchmakingRejectedMessage MessageMatchmakingRejected 的 data
type MatchmakingRejectedMessage struct {
	Mode   string `json:"mode"`
	Reason string `json:"reason"` // 不满足的条件, 如余额不足
}

// Join 加入玩法的匹配队列, 凑够一局时立即创建对局, 返回加入后的匹配状态
//
// 已在同一个队列中时不重复加入; 已在其他队列中返回 AlreadyQueued, 已在对局中返回 InMatch;
// 玩法实现了 JoinChecker 且拒绝时返回 *RejectedError。每局不止一个真人的玩法记录来源, 组局时防串通。
func Join(ctx context.Context, userID uint64, modeCode string, from Origin) (*MatchmakingStatus, error) {
	mode, err := lookupMode(ctx, modeCode)
	if err != nil {
		return nil, err
	}
	state, err := queryUserMatchState(db.DB(ctx), userID)
	if err != nil {
		return nil, err
	}
	if state.Active != 0 {
		return nil, fault.Conflict(InMatch)
	}
	previousMatchID := state.Latest
	if checker, ok := mode.(JoinChecker); ok {
		if err := checker.CheckJoin(ctx, userID); err != nil {
			return nil, err
		}
	}
	origin, err := encodeOrigin(ctx, mode, userID, from, previousMatchID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UnixMilli()
	var result []interface{}
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		// 准入检查和来源查询可能耗时; 真正入队前与建局共用用户锁再检查一次。
		if err := lockMatchUsers(tx, []uint64{userID}); err != nil {
			return err
		}
		state, err := queryUserMatchState(tx, userID)
		if err != nil {
			return err
		}
		if state.Active != 0 {
			return fault.Conflict(InMatch)
		}
		if state.Latest != previousMatchID {
			return fault.Conflict(MatchmakingFailed)
		}
		result, err = joinScript.Run(ctx, db.Redis, queueKeys(modeCode), userID, modeCode, now, origin).Slice()
		return err
	})
	if err != nil {
		return nil, err
	}
	switch result[0].(int64) {
	case 2:
		return nil, fault.Conflict(AlreadyQueued)
	case 0:
		// 立即补齐时下面的 Form 就会开局, 不需要补位任务
		if fillsWithBots(mode) && mode.BotFillAfter() > 0 {
			if err := enqueueBotFill(ctx, modeCode, userID, now, mode.BotFillAfter()); err != nil {
				logger.ErrorF(ctx, "[Match] enqueue bot fill of %s failed: %v", modeCode, err)
			}
		}
		if _, err := form(ctx, modeCode); err != nil {
			logger.ErrorF(ctx, "[Match] form %s failed: %v", modeCode, err)
		}
		pushQueueCount(ctx, modeCode)
	}
	return QueryMatchmakingStatus(ctx, userID)
}

// Leave 离开匹配队列, 不在队列中时什么都不做
func Leave(ctx context.Context, userID uint64) error {
	return leaveQueue(ctx, userID, nil)
}

// leaveModeQueue 在已知用户所在队列 modeCode 时执行原子退队脚本, 返回是否实际移出队列
func leaveModeQueue(ctx context.Context, userID uint64, modeCode string, previous *uint64) (bool, error) {
	args := []interface{}{userID, modeCode}
	if previous != nil {
		args = append(args, strconv.FormatUint(*previous, 10))
	}
	left, err := leaveScript.Run(ctx, db.Redis, queueKeys(modeCode), args...).Int()
	return left == 1, err
}

// previous 非空时仅清理同一次匹配版本的队列, 不撤销玩家后来主动发起的新匹配。
func leaveQueue(ctx context.Context, userID uint64, previous *uint64) error {
	modeCode, err := db.Redis.HGet(ctx, queueUsersKey, strconv.FormatUint(userID, 10)).Result()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return err
	}
	left, err := leaveModeQueue(ctx, userID, modeCode, previous)
	if err != nil {
		return err
	}
	if left {
		pushQueueCount(ctx, modeCode)
	}
	return nil
}

// staleQueueEntry 成功开局后仍残留在队列中的同版本入队记录
type staleQueueEntry struct {
	UserID   uint64
	ModeCode string
	MatchID  uint64
}

// collectStaleQueues 从 HMGET 返回值中筛选出仍挂在任意队列上的已入座玩家
func collectStaleQueues(admitted []queuedUser, modes []interface{}) []staleQueueEntry {
	var stale []staleQueueEntry
	for i, user := range admitted {
		if i >= len(modes) {
			break
		}
		modeCode, ok := modes[i].(string)
		if ok && modeCode != "" {
			stale = append(stale, staleQueueEntry{UserID: user.UserID, ModeCode: modeCode, MatchID: user.MatchID})
		}
	}
	return stale
}

// clearMatchedQueues 在建局事务提交后批量检查并清理同版本的残留队列, 避免持 Postgres 咨询锁跨多次 Redis 网络调用
func clearMatchedQueues(ctx context.Context, admitted []queuedUser) {
	if len(admitted) == 0 {
		return
	}
	fields := make([]string, len(admitted))
	for i, user := range admitted {
		fields[i] = strconv.FormatUint(user.UserID, 10)
	}
	modes, err := db.Redis.HMGet(ctx, queueUsersKey, fields...).Result()
	if err != nil {
		logger.ErrorF(ctx, "[Match] inspect stale queues for matched users failed: %v", err)
		return
	}
	stale := collectStaleQueues(admitted, modes)
	if len(stale) == 0 {
		return
	}
	var affected []string
	for _, entry := range stale {
		prev := entry.MatchID
		left, err := leaveModeQueue(ctx, entry.UserID, entry.ModeCode, &prev)
		if err != nil {
			logger.ErrorF(ctx, "[Match] clear stale queue %s of user %d failed: %v", entry.ModeCode, entry.UserID, err)
			continue
		}
		if left && !slices.Contains(affected, entry.ModeCode) {
			affected = append(affected, entry.ModeCode)
		}
	}
	for _, modeCode := range affected {
		pushQueueCount(ctx, modeCode)
	}
}

// QueryMatchmakingStatus 获取用户的匹配状态
func QueryMatchmakingStatus(ctx context.Context, userID uint64) (*MatchmakingStatus, error) {
	status := &MatchmakingStatus{}
	member := strconv.FormatUint(userID, 10)
	modeCode, err := db.Redis.HGet(ctx, queueUsersKey, member).Result()
	switch {
	case errors.Is(err, redis.Nil):
	case err != nil:
		return nil, err
	default:
		queueKey := queueKeyPrefix + modeCode
		pipe := db.Redis.Pipeline()
		scoreCmd := pipe.ZScore(ctx, queueKey, member)
		cardCmd := pipe.ZCard(ctx, queueKey)
		_, err := pipe.Exec(ctx)
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		score, scoreErr := scoreCmd.Result()
		if scoreErr != nil && !errors.Is(scoreErr, redis.Nil) {
			return nil, scoreErr
		}
		if scoreErr == nil {
			count, cardErr := cardCmd.Result()
			if cardErr != nil {
				return nil, cardErr
			}
			status.Queue = &QueueStatus{Mode: modeCode, JoinedAt: time.UnixMilli(int64(score)), Count: count}

			// 玩法已不存在时队列会在巡检时清空, 这里只是少了开局人数
			if mode, err := lookupMode(ctx, modeCode); err == nil {
				status.Queue.Capacity = mode.MaxHumans()
			}
		}
	}

	state, err := queryUserMatchState(db.DB(ctx), userID)
	if err != nil {
		return nil, err
	}
	if state.Active != 0 {
		status.MatchID = &state.PublicID
		// 读队列后可能刚好完成建局, 已提交的对局优先于较早读到的排队状态。
		status.Queue = nil
	}
	return status, nil
}

// Form 从玩法的队列中取出玩家创建对局, 直到挑不出可以开局的一批人; 取出过玩家时把新的人数推送给队列中剩下的人
//
// 补位任务到期和巡检时调用, 多个实例同时调用是安全的。
// 创建失败时这一批玩家已被移出队列, 推送 MessageMatchmakingFailed 让他们重新匹配, 避免同一个错误反复发生。
func Form(ctx context.Context, modeCode string) error {
	popped, err := form(ctx, modeCode)
	if popped {
		pushQueueCount(ctx, modeCode)
	}
	return err
}

// form 同 Form, 但不推送人数, 返回是否取出过玩家
func form(ctx context.Context, modeCode string) (bool, error) {
	mode, err := lookupMode(ctx, modeCode)
	if err != nil {
		return false, err
	}
	count := mode.MaxHumans()
	keys := queueKeys(modeCode)
	changed := false
	for {
		cutoff := ""
		if fillsWithBots(mode) {
			cutoff = strconv.FormatInt(time.Now().Add(-mode.BotFillAfter()).UnixMilli(), 10)
		}
		popped, err := popScript.Run(ctx, db.Redis, keys, count, mode.MinHumans(), cutoff, modeCode, popScanLimit).StringSlice()
		if err != nil {
			return changed, err
		}
		if len(popped) == 0 {
			return changed, nil
		}
		changed = true
		queued, err := decodeQueuedUsers(popped)
		if err != nil {
			return true, err
		}

		result, err := createMatch(ctx, mode, queued)
		if err != nil {
			pushMatchmakingFailed(ctx, modeCode, queued)
			forgetOrigins(ctx, queued)
			return true, err
		}
		for _, rejected := range result.Rejected {
			if err := ws.SendToUser(ctx, rejected.UserID, MessageMatchmakingRejected, MatchmakingRejectedMessage{Mode: modeCode, Reason: rejected.Reason}); err != nil {
				logger.ErrorF(ctx, "[Match] push matchmaking rejected to %d failed: %v", rejected.UserID, err)
			}
		}
		if result.Match == nil {
			// 剩下的人不够开局, 放回队列等下一次组局; 现在再取一次还是同一批人, 直接返回
			if len(result.Requeue) > 0 {
				if err := requeue(ctx, modeCode, result.Requeue); err != nil {
					pushMatchmakingFailed(ctx, modeCode, result.Requeue)
					forgetOrigins(ctx, queued)
					return true, err
				}
			}
			forgetOrigins(ctx, queued)
			return true, nil
		}
		forgetOrigins(ctx, queued)
		afterChange(ctx, nil, result.Match, result.Players)
		result.Hooks.run(ctx)
	}
}

// decodeQueuedUsers 保留 Lua 返回的字符串整数, 不经过 JSON 浮点数转换。
func decodeQueuedUsers(values []string) ([]queuedUser, error) {
	if len(values)%4 != 0 {
		return nil, errors.New("match: invalid popped queue data")
	}
	users := make([]queuedUser, 0, len(values)/4)
	for i := 0; i < len(values); i += 4 {
		userID, err := strconv.ParseUint(values[i], 10, 64)
		if err != nil {
			return nil, err
		}
		joinedAt, err := strconv.ParseInt(values[i+1], 10, 64)
		if err != nil {
			return nil, err
		}
		matchID, err := strconv.ParseUint(values[i+2], 10, 64)
		if err != nil {
			return nil, err
		}
		users = append(users, queuedUser{UserID: userID, JoinedAt: joinedAt, MatchID: matchID, Origin: values[i+3]})
	}
	return users, nil
}

// dropQueue 玩法已不存在(如地图被删除)时清空它的队列, 推送 MessageMatchmakingFailed 让这些用户重新匹配
func dropQueue(ctx context.Context, modeCode string) error {
	popped, err := dropScript.Run(ctx, db.Redis, queueKeys(modeCode), modeCode).Int64Slice()
	if err != nil || len(popped) == 0 {
		return err
	}
	users := make([]queuedUser, len(popped))
	for i, userID := range popped {
		users[i] = queuedUser{UserID: uint64(userID)}
	}
	pushMatchmakingFailed(ctx, modeCode, users)
	return nil
}

// fillsWithBots 玩法是否用人机补齐空位
func fillsWithBots(mode Mode) bool {
	return mode.MinHumans() < mode.PlayerCount()
}

// queuedUserIDs 提取排队用户列表中的用户 ID
func queuedUserIDs(users []queuedUser) []uint64 {
	ids := make([]uint64, len(users))
	for i, user := range users {
		ids[i] = user.UserID
	}
	return ids
}

// requeue 把用户按原来的加入时间放回队列
//
// 用户在取出后到放回前离开队列时, 离开不会生效, 仍会被放回队列。
func requeue(ctx context.Context, modeCode string, users []queuedUser) error {
	return db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		ids := queuedUserIDs(users)
		if err := lockMatchUsers(tx, ids); err != nil {
			return err
		}
		states, err := queryUserMatchStates(tx, ids)
		if err != nil {
			return err
		}
		args := make([]interface{}, 0, 1+len(users)*3)
		args = append(args, modeCode)
		for _, user := range users {
			// 人数不足的组局事务结束后, 该账号可能已由另一请求进入对局。
			state := states[user.UserID]
			if state.Active == 0 && state.Latest == user.MatchID {
				args = append(args, user.UserID, user.JoinedAt, user.Origin)
			}
		}
		if len(args) == 1 {
			return nil
		}
		return requeueScript.Run(ctx, db.Redis, queueKeys(modeCode), args...).Err()
	})
}

// encodeOrigin 记录入队前的最后一局, 多人玩法另外记录防串通来源。
//
// 是否限制同 IP 和避开最近几局按排位设置; 最近几局只看同一类玩法, 即代码前缀相同(如 ranked)的对局。
func encodeOrigin(ctx context.Context, mode Mode, userID uint64, from Origin, matchID uint64) (string, error) {
	origin := queueOrigin{MatchID: strconv.FormatUint(matchID, 10)}
	if mode.MaxHumans() <= 1 {
		raw, err := json.Marshal(origin)
		return string(raw), err
	}
	cfg, err := settings.Ranked.Get(ctx)
	if err != nil {
		return "", err
	}
	origin.Device = from.Device
	if cfg.SeparateIP {
		origin.IP = from.IP
	}
	if cfg.AvoidRecent > 0 {
		prefix, _, _ := strings.Cut(mode.Code(), ":")
		if origin.Recent, err = recentOpponents(db.DB(ctx), userID, prefix, cfg.AvoidRecent); err != nil {
			return "", err
		}
	}
	raw, err := json.Marshal(origin)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// recentOpponents 用户在代码前缀为 prefix 的玩法中最近 n 局一起打过的真人
func recentOpponents(tx *gorm.DB, userID uint64, prefix string, n int) ([]string, error) {
	recent := tx.Model(&Player{}).
		Joins("JOIN matches ON matches.id = match_players.match_id").
		Where("match_players.user_id = ? AND matches.mode LIKE ?", userID, prefix+":%").
		Order("match_players.match_id DESC").Limit(n).
		Select("match_players.match_id")
	var userIDs []uint64
	if err := tx.Model(&Player{}).
		Where("match_id IN (?) AND user_id NOT IN ?", recent, []uint64{0, userID}).
		Distinct("user_id").Pluck("user_id", &userIDs).Error; err != nil {
		return nil, err
	}
	members := make([]string, len(userIDs))
	for i, id := range userIDs {
		members[i] = strconv.FormatUint(id, 10)
	}
	return members, nil
}

// forgetOrigins 处理完取出的一批人后删除已不在队列中的人的来源, 失败只记录日志
func forgetOrigins(ctx context.Context, users []queuedUser) {
	args := make([]interface{}, len(users))
	for i, user := range users {
		args[i] = user.UserID
	}
	if err := forgetScript.Run(ctx, db.Redis, []string{queueUsersKey, queueOriginsKey}, args...).Err(); err != nil {
		logger.ErrorF(ctx, "[Match] forget origins failed: %v", err)
	}
}

// pushQueueCount 把队列中的人数推送给队列中的每个人, 失败只记录日志
func pushQueueCount(ctx context.Context, modeCode string) {
	members, err := db.Redis.ZRange(ctx, queueKeyPrefix+modeCode, 0, -1).Result()
	if err != nil {
		logger.ErrorF(ctx, "[Match] load queue %s failed: %v", modeCode, err)
		return
	}
	userIDs := make([]uint64, 0, len(members))
	for _, member := range members {
		if userID, err := strconv.ParseUint(member, 10, 64); err == nil {
			userIDs = append(userIDs, userID)
		}
	}
	if err := ws.SendToUsers(ctx, userIDs, MessageQueueUpdated, QueueUpdatedMessage{Mode: modeCode, Count: int64(len(members))}); err != nil {
		logger.ErrorF(ctx, "[Match] push queue count of %s failed: %v", modeCode, err)
	}
}

// pushMatchmakingFailed 通知被移出队列的用户重新匹配
func pushMatchmakingFailed(ctx context.Context, modeCode string, users []queuedUser) {
	userIDs := queuedUserIDs(users)
	if err := ws.SendToUsers(ctx, userIDs, MessageMatchmakingFailed, MatchmakingFailedMessage{Mode: modeCode}); err != nil {
		logger.ErrorF(ctx, "[Match] push matchmaking failed to %v failed: %v", userIDs, err)
	}
}

// rejectedUser 开局时被玩法拒绝的用户
type rejectedUser struct {
	UserID uint64
	Reason string
}

// formResult 一次组局的结果
type formResult struct {
	Match    *Match // 没有开局时为 nil
	Players  []Player
	Rejected []rejectedUser // 被 Admit 拒绝的用户, 已移出队列
	Requeue  []queuedUser   // 没有开局时需要放回队列的用户
	Hooks    *commitHooks   // 开局时玩法登记的提交后回调
}

// errNotEnough 准入后真人不够 MinHumans, 回滚已创建的对局和准入时的写入
var errNotEnough = errors.New("match: not enough humans")

// lockMatchUsers 入队、建局和回队共用用户锁, 按固定顺序取得直到事务结束。
func lockMatchUsers(tx *gorm.DB, userIDs []uint64) error {
	ids := slices.Clone(userIDs)
	slices.Sort(ids)
	for _, userID := range slices.Compact(ids) {
		if err := db.Lock(tx, fmt.Sprintf("match_user:%d", userID)); err != nil {
			return err
		}
	}
	return nil
}

// createMatch 为取出的玩家创建对局, 不够的座位由人机补齐, 座位随机分配
//
// 已在对局中的玩家被跳过; 每个真人通过 Admit 后才入座, 通过的真人不够 MinHumans 时不创建对局, 需要把这些人放回队列。
func createMatch(ctx context.Context, mode Mode, queued []queuedUser) (*formResult, error) {
	result := &formResult{}
	var admitted []queuedUser
	txCtx, hooks := withCommitHooks(ctx)
	err := db.DB(txCtx).Transaction(func(tx *gorm.DB) error {
		userIDs := queuedUserIDs(queued)
		if err := lockMatchUsers(tx, userIDs); err != nil {
			return err
		}
		states, err := queryUserMatchStates(tx, userIDs)
		if err != nil {
			return err
		}
		candidates := make([]queuedUser, 0, len(queued))
		for _, user := range queued {
			state := states[user.UserID]
			if state.Active != 0 {
				continue
			}
			if state.Latest == user.MatchID {
				candidates = append(candidates, user)
			} else {
				result.Rejected = append(result.Rejected, rejectedUser{UserID: user.UserID, Reason: MatchmakingFailed})
			}
		}
		if len(candidates) < mode.MinHumans() {
			admitted = candidates
			return errNotEnough
		}

		m := &Match{Mode: mode.Code(), Status: StatusPlaying}
		if err := tx.Create(m).Error; err != nil {
			return err
		}
		for _, user := range candidates {
			// 每个人在自己的保存点中准入, 被拒绝时只撤销该玩家的写入和登记的回调
			registered := hooks.len()
			err := tx.Transaction(func(tx *gorm.DB) error {
				return mode.Admit(tx, m, user.UserID)
			})
			var rejected *RejectedError
			switch {
			case errors.As(err, &rejected):
				hooks.truncate(registered)
				result.Rejected = append(result.Rejected, rejectedUser{UserID: user.UserID, Reason: rejected.Reason})
			case err != nil:
				return err
			default:
				admitted = append(admitted, user)
			}
		}
		if len(admitted) < mode.MinHumans() {
			return errNotEnough
		}

		humans := queuedUserIDs(admitted)
		players, err := seatPlayers(tx, m.ID, humans, mode)
		if err != nil {
			return err
		}
		if err := tx.Create(&players).Error; err != nil {
			return err
		}

		phase, err := mode.Start(tx, m, players)
		if err != nil {
			return err
		}
		if phase == nil {
			return errors.New("match: Start returned nil phase")
		}
		if err := enterPhase(tx, m, phase); err != nil {
			return err
		}
		if err := tx.Where("match_id = ?", m.ID).Order("seat").Find(&players).Error; err != nil {
			return err
		}
		result.Match, result.Players, result.Hooks = m, players, hooks
		return nil
	})
	if errors.Is(err, errNotEnough) {
		return &formResult{Rejected: result.Rejected, Requeue: admitted}, nil
	}
	if err != nil {
		return nil, err
	}

	// pop 到取得用户锁之间可能有重复请求重新入队; 事务提交释放锁后再批量清理同版本残留队列, 不跨锁执行 Redis 网络调用。
	clearMatchedQueues(ctx, admitted)
	return result, nil
}

// seatPlayers 随机分配座位, 真人之外的座位由人机补齐, 昵称从昵称库中随机选取, 按座位号排序
func seatPlayers(tx *gorm.DB, matchID uint64, humans []uint64, mode Mode) ([]Player, error) {
	count := mode.PlayerCount()
	names, err := bot.PickNames(tx, count-len(humans))
	if err != nil {
		return nil, err
	}
	seats := rand.Perm(count)
	players := make([]Player, count)
	for i := range count {
		player := Player{MatchID: matchID, Seat: int16(seats[i] + 1)}
		if i < len(humans) {
			player.UserID = humans[i]
		} else {
			player.BotName = names[i-len(humans)]
		}
		players[player.Seat-1] = player
	}
	return players, nil
}
