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
	"errors"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/ws"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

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
	if from.Agent != nil {
		from.Agent.Mode = modeCode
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
		if err := checkAgentEntry(tx, modeCode, queuedUser{UserID: userID, Agent: from.Agent, JoinedAt: now}); err != nil {
			return err
		}
		keys := queueKeys(modeCode)
		args := []any{userID, modeCode, now, origin}
		if from.Agent != nil {
			keys = append(keys, agentQueuesKey)
			args = append(args, now+agentQueueLifetime.Milliseconds())
		}
		result, err = joinScript.Run(ctx, db.Redis, keys, args...).Slice()
		return err
	})
	if err != nil {
		return nil, err
	}
	switch result[0].(int64) {
	case 3:
		return nil, fault.Conflict("匹配请求已结束，请使用新的 request_id")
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
			for _, u := range queued {
				if u.UserID == rejected.UserID {
					rejectAgent(ctx, u, rejected.Reason)
					break
				}
			}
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
	for _, u := range users {
		rejectAgent(ctx, u, MatchmakingFailed)
	}
	userIDs := queuedUserIDs(users)
	if err := ws.SendToUsers(ctx, userIDs, MessageMatchmakingFailed, MatchmakingFailedMessage{Mode: modeCode}); err != nil {
		logger.ErrorF(ctx, "[Match] push matchmaking failed to %v failed: %v", userIDs, err)
	}
}
