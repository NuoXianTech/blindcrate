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
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func init() {
	condition.Register(TypeNoActiveMatch, "不在对局中", "现在没有进行中的对局, 已经可以离开的对局不算; 用于不想让玩家在对局中途做的事, 如购买某些商品、领取活动奖励", checkNoActiveMatch)
	mailbox.RegisterSource(SourceMatchCancel, "对局取消")
}

type activeMatchMemoKey struct{}

// noActiveMatchParams 不在对局中没有参数
type noActiveMatchParams struct{}

func checkNoActiveMatch(tx *gorm.DB, userID uint64, _ *noActiveMatchParams) (*condition.Progress, error) {
	matchID, err := condition.Memo(tx, userID, activeMatchMemoKey{}, func() (uint64, error) {
		return activeMatchID(tx, userID)
	})
	if err != nil {
		return nil, err
	}
	return &condition.Progress{Met: matchID == 0, Text: "不在对局中"}, nil
}

// AdvanceFunc 在锁定对局的事务内执行, 返回非 nil 的阶段时切换到该阶段
type AdvanceFunc func(tx *gorm.DB, m *Match, players []Player) (*Phase, error)

// Advance 锁定进行中的对局后执行 fn, 玩家操作和阶段超时都通过它推进对局
//
// fn 返回错误时整个事务回滚; 返回 nil 阶段时只提交 fn 自己的写入, 不切换阶段。
// 对局不存在时返回 MatchNotFound, 不在进行中时返回 MatchNotPlaying, 都不调用 fn。
// 同一局的 Advance 在对局行锁上排队, fn 中看到的总是最新状态。
// 切换阶段后, 提交后设置新阶段的超时任务并推送 MessageUpdated; 推送和设置超时失败只记录日志, 超时任务由巡检补上。
// fn 中用 AfterCommit 登记的回调在提交后执行, 在 MessageUpdated 之后。
func Advance(ctx context.Context, matchID uint64, fn AdvanceFunc) (*Match, error) {
	return advance(ctx, func(tx *gorm.DB, m *Match) error {
		return lockMatch(tx, m, matchID)
	}, fn)
}

// AdvanceForPlayer 按公开编号锁定玩家参与的对局。与超时任务、管理员操作共用同一行锁。
func AdvanceForPlayer(ctx context.Context, userID uint64, id PublicID, fn AdvanceFunc) (*Match, error) {
	return advance(ctx, func(tx *gorm.DB, m *Match) error {
		return m.ForPlayer(tx.Clauses(clause.Locking{Strength: "UPDATE"}), userID, id)
	}, fn)
}

func advance(ctx context.Context, lock func(*gorm.DB, *Match) error, fn AdvanceFunc) (*Match, error) {
	var (
		m        Match
		players  []Player
		previous Match
		changed  bool
	)
	txCtx, hooks := withCommitHooks(ctx)
	err := db.DB(txCtx).Transaction(func(tx *gorm.DB) error {
		if err := lock(tx, &m); err != nil {
			return err
		}
		if m.Status != StatusPlaying {
			return fault.Conflict(MatchNotPlaying)
		}
		if err := tx.Where("match_id = ?", m.ID).Order("seat").Find(&players).Error; err != nil {
			return err
		}

		previous = m
		phase, err := fn(tx, &m, players)
		if err != nil {
			return err
		}
		if phase == nil {
			return nil
		}
		changed = true
		if err := enterPhase(tx, &m, phase); err != nil {
			return err
		}
		// 钩子可能写入了名次, 推送前重新读取
		return tx.Where("match_id = ?", m.ID).Order("seat").Find(&players).Error
	})
	if err != nil {
		return nil, err
	}
	if changed {
		afterChange(ctx, &previous, &m, players)
	}
	hooks.run(ctx)
	return &m, nil
}

// Cancel 取消进行中的对局, 用于对局卡住等异常情况, 并向所有真人玩家发送通知邮件, 返回取消后的对局
//
// 玩法已不再注册时不调用 OnCancel, 入场费等需要手动处理。
func Cancel(ctx context.Context, matchID uint64, reason string) (*Match, error) {
	var (
		m        Match
		players  []Player
		previous Match
		sent     *mailbox.Sent
	)
	txCtx, hooks := withCommitHooks(ctx)
	err := db.DB(txCtx).Transaction(func(tx *gorm.DB) error {
		if err := lockMatch(tx, &m, matchID); err != nil {
			return err
		}
		if m.Status != StatusPlaying {
			return fault.Conflict(MatchNotPlaying)
		}
		if err := tx.Where("match_id = ?", matchID).Order("seat").Find(&players).Error; err != nil {
			return err
		}
		modeFound := true
		mode, err := lookupMode(ctx, m.Mode)
		switch {
		case err != nil && err.Error() == ModeNotFound:
			modeFound = false
			logger.WarnF(ctx, "[Match] mode %s of match %d is not registered, cancel without OnCancel", m.Mode, m.ID)
		case err != nil:
			return err
		default:
			if err := mode.OnCancel(tx, &m, players); err != nil {
				return err
			}
		}

		previous = m
		now := time.Now()
		m.Status = StatusCancelled
		m.PhaseEndsAt = nil
		m.FinishedAt = &now
		m.Version++
		if err := tx.Model(&m).Updates(map[string]interface{}{
			"status":        m.Status,
			"phase_ends_at": nil,
			"finished_at":   now,
			"version":       m.Version,
		}).Error; err != nil {
			return err
		}

		mails := make([]mailbox.Mail, 0, len(players))
		sourceID := m.PublicID.String()
		content := cancelMailContent(sourceID, reason, modeFound)
		for _, p := range players {
			if p.IsBot() {
				continue
			}
			mails = append(mails, mailbox.Mail{
				UserID:   p.UserID,
				Source:   SourceMatchCancel,
				SourceID: sourceID,
				Title:    cancelMailTitle,
				Content:  content,
			})
		}
		sent, err = mailbox.Send(tx, mails)
		return err
	})
	if err != nil {
		return nil, err
	}
	afterChange(ctx, &previous, &m, players)
	hooks.run(ctx)
	sent.Push(ctx)
	return &m, nil
}

// cancelMailContent 构造管理员取消对局通知邮件正文
func cancelMailContent(matchID, reason string, modeFound bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你参与的对局 #%s 已被管理员取消。", matchID)
	if trimmed := strings.TrimSpace(reason); trimmed != "" {
		fmt.Fprintf(&b, "原因: %s。", trimmed)
	}
	if modeFound {
		b.WriteString("已扣除的入场费与冻结资金已自动退还。")
	} else {
		b.WriteString("该玩法已下线, 如有资金未退还请联系管理员处理。")
	}
	return b.String()
}

// SetRanks 写入名次, 在钩子中对局结束前调用, ranks 为座位号 -> 名次
func SetRanks(tx *gorm.DB, matchID uint64, ranks map[int16]int16) error {
	for seat, rank := range ranks {
		if err := tx.Model(&Player{}).Where("match_id = ? AND seat = ?", matchID, seat).Update("rank", rank).Error; err != nil {
			return err
		}
	}
	return nil
}

// lockMatch 锁定对局, 同一局的推进、超时和取消互斥
func lockMatch(tx *gorm.DB, m *Match, matchID uint64) error {
	if err := m.Exact(tx.Clauses(clause.Locking{Strength: "UPDATE"}), matchID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fault.NotFound(MatchNotFound)
		}
		return err
	}
	return nil
}

// enterPhase 切换到下一个阶段并写库, phase.Finish 时结束对局
func enterPhase(tx *gorm.DB, m *Match, phase *Phase) error {
	now := time.Now()
	m.Version++
	updates := map[string]interface{}{"version": m.Version}
	if phase.Finish {
		m.Status = StatusFinished
		m.PhaseEndsAt = nil
		m.FinishedAt = &now
		updates["status"] = m.Status
		updates["phase_ends_at"] = nil
		updates["finished_at"] = now
	} else {
		if phase.Name == "" || len(phase.Name) > 32 || phase.Duration < 0 || (phase.Duration > 0 && !phase.EndsAt.IsZero()) {
			return errors.New("match: invalid phase")
		}
		m.Phase = phase.Name
		m.Round = phase.Round
		m.PhaseEndsAt = nil
		if !phase.EndsAt.IsZero() {
			endsAt := phase.EndsAt
			m.PhaseEndsAt = &endsAt
			payload := phaseTimeoutPayload{MatchID: m.ID, Version: m.Version}
			AfterCommit(tx, func(context.Context) { scheduleDeadline(endsAt, payload) })
		} else if phase.Duration > 0 {
			endsAt := now.Add(phase.Duration)
			m.PhaseEndsAt = &endsAt
		}
		updates["phase"] = m.Phase
		updates["round"] = m.Round
		updates["phase_ends_at"] = m.PhaseEndsAt
		if phase.Release && m.ReleasedAt == nil {
			m.ReleasedAt = &now
			updates["released_at"] = now
		}
	}
	return tx.Model(m).Updates(updates).Error
}

// afterChange 对局状态变化并提交后, 取消上一阶段未到期的超时任务, 设置新阶段的超时任务并推送
func afterChange(ctx context.Context, previous, m *Match, players []Player) {
	// 提前切换时撤销旧任务，已到期的任务可能正在执行。
	if previous != nil && previous.PhaseEndsAt != nil && time.Now().Before(*previous.PhaseEndsAt) {
		cancelPhaseTimeout(ctx, previous)
	}
	if m.Status == StatusPlaying && m.PhaseEndsAt != nil {
		if err := enqueuePhaseTimeout(ctx, m); err != nil {
			logger.ErrorF(ctx, "[Match] enqueue phase timeout of match %d failed: %v", m.ID, err)
		}
	}
	for _, p := range players {
		if p.AgentTokenID != 0 {
			db.Redis.Publish(ctx, AgentEvents(p.AgentTokenID), "changed")
		}
	}
	pushUpdate(ctx, m, players)
}
