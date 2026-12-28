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
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// fillsWithBots 玩法是否用人机补齐空位
func fillsWithBots(mode Mode) bool {
	return mode.MinHumans() < mode.PlayerCount()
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
				if err := checkAgentEntry(tx, mode.Code(), user); err != nil {
					return err
				}
				return mode.Admit(tx, m, user.UserID, user.Agent)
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

		players, err := seatPlayers(tx, m.ID, admitted, mode)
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
func seatPlayers(tx *gorm.DB, matchID uint64, humans []queuedUser, mode Mode) ([]Player, error) {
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
			player.UserID = humans[i].UserID
			if ticket := humans[i].Agent; ticket != nil {
				player.AgentTokenID = ticket.TokenID
				player.AgentRequest = ticket.RequestID
			}
		} else {
			player.BotName = names[i-len(humans)]
		}
		players[player.Seat-1] = player
	}
	return players, nil
}
