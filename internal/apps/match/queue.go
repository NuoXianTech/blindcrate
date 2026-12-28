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
	"slices"
	"strconv"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Origin 加入队列时的来源, 用于防串通
type Origin struct {
	Agent  *AgentTicket
	IP     string // 客户端 IP
	Device string // 设备标识, 见 deviceCookieName
}

// queueOrigin 存在 queueOriginsKey 中的匹配版本和来源, 只有多人玩法记录防串通信息
type queueOrigin struct {
	Agent   *AgentTicket `json:"agent,omitempty"`
	MatchID string       `json:"match_id"`         // 入队前最后参与的对局 ID, 字符串避免 Lua JSON 精度丢失
	IP      string       `json:"ip,omitempty"`     // 关闭同 IP 限制时为空
	Device  string       `json:"device,omitempty"` // 没有设备标识时为空
	Recent  []string     `json:"recent,omitempty"` // 同一类玩法最近几局中一起打过的真人
}

// queuedUser 从队列中取出的用户
type queuedUser struct {
	Agent    *AgentTicket
	UserID   uint64
	JoinedAt int64  // 加入队列的毫秒时间戳
	MatchID  uint64 // 入队前最后参与的对局, 之后变化说明该请求已被其他开局取代
	Origin   string // 取出时的来源 JSON, 回队时原样恢复匹配版本和防串通信息
}

// Leave 离开匹配队列, 不在队列中时什么都不做
func Leave(ctx context.Context, userID uint64) error {
	ticket, err := queuedTicket(ctx, userID)
	if err != nil {
		return err
	}
	if ticket != nil {
		_, err = AgentQueue(ctx, &agent.Token{ID: ticket.TokenID, UserID: userID}, ticket.RequestID, true)
		return err
	}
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
		var origin queueOrigin
		if err := json.Unmarshal([]byte(values[i+3]), &origin); err != nil {
			return nil, err
		}
		users = append(users, queuedUser{Agent: origin.Agent, UserID: userID, JoinedAt: joinedAt, MatchID: matchID, Origin: values[i+3]})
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
// 智能体在组局期间取消、失去授权或排队超时，不再回队。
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
				if user.Agent != nil {
					if err := checkAgentEntry(tx, modeCode, user); err != nil {
						var rejected *RejectedError
						if !errors.As(err, &rejected) {
							return err
						}
						rejectAgent(ctx, user, rejected.Reason)
						continue
					}
				}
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
	origin := queueOrigin{Agent: from.Agent, MatchID: strconv.FormatUint(matchID, 10)}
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
