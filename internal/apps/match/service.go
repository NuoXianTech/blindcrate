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
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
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

// commitHooksKey 对局事务的 context 中提交后回调的 key
type commitHooksKey struct{}

// commitHooks 对局事务提交后要执行的回调
type commitHooks struct {
	fns []func(ctx context.Context)
}

// withCommitHooks 返回带有回调列表的 context, 在它上面开启的事务中可以调用 AfterCommit
func withCommitHooks(ctx context.Context) (context.Context, *commitHooks) {
	hooks := &commitHooks{}
	return context.WithValue(ctx, commitHooksKey{}, hooks), hooks
}

func (h *commitHooks) len() int { return len(h.fns) }

// truncate 撤销保存点回滚前登记的回调
func (h *commitHooks) truncate(n int) { h.fns = h.fns[:n] }

// run 按登记顺序执行回调, 需要在事务提交后调用
func (h *commitHooks) run(ctx context.Context) {
	for _, fn := range h.fns {
		fn(ctx)
	}
}

// AfterCommit 登记对局事务提交后执行的回调, 如 reward.Result.Push 和玩法自己的推送; 事务回滚时不执行
//
// 只能在 Mode 的钩子和 AdvanceFunc 中调用, 回调在推送 MessageUpdated 之后按登记顺序执行;
// Admit 拒绝玩家时, 该玩家准入时登记的回调一起撤销。在其他事务中调用时回调被丢弃并记录日志。
func AfterCommit(tx *gorm.DB, fn func(ctx context.Context)) {
	ctx := tx.Statement.Context
	hooks, ok := ctx.Value(commitHooksKey{}).(*commitHooks)
	if !ok {
		logger.ErrorF(ctx, "[Match] AfterCommit called outside a match transaction")
		return
	}
	hooks.fns = append(hooks.fns, fn)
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
	pushUpdate(ctx, m, players)
}

// PlayerDetail 管理后台看到的座位, 附带真人的昵称和头像
type PlayerDetail struct {
	Player
	IsBot     bool   `json:"is_bot"`
	Nickname  string `json:"nickname"` // 真人的昵称, 未设置时为用户名; 人机为人机的昵称
	AvatarURL string `json:"avatar_url"`
}

// MatchDetail 对局及其全部座位, 按座位号排序
type MatchDetail struct {
	Match
	Players []PlayerDetail `json:"players"`
}

// LoadDetails 补全对局的座位和真人的昵称, 保持 matches 的顺序
func LoadDetails(tx *gorm.DB, matches []Match) ([]MatchDetail, error) {
	details := make([]MatchDetail, len(matches))
	if len(matches) == 0 {
		return details, nil
	}
	byID := make(map[uint64]*MatchDetail, len(matches))
	ids := make([]uint64, len(matches))
	for i := range matches {
		details[i] = MatchDetail{Match: matches[i], Players: []PlayerDetail{}}
		byID[matches[i].ID] = &details[i]
		ids[i] = matches[i].ID
	}

	var players []Player
	if err := tx.Where("match_id IN ?", ids).Order("match_id, seat").Find(&players).Error; err != nil {
		return nil, err
	}
	profiles, err := loadProfiles(tx, players)
	if err != nil {
		return nil, err
	}
	for _, player := range players {
		detail := byID[player.MatchID]
		detail.Players = append(detail.Players, newPlayerDetail(player, profiles))
	}
	return details, nil
}

// loadProfiles 获取座位上真人的用户信息
func loadProfiles(tx *gorm.DB, players []Player) (map[uint64]auth.User, error) {
	var userIDs []uint64
	for _, player := range players {
		if !player.IsBot() {
			userIDs = append(userIDs, player.UserID)
		}
	}
	profiles := make(map[uint64]auth.User, len(userIDs))
	if len(userIDs) == 0 {
		return profiles, nil
	}
	var users []auth.User
	if err := tx.Select("id", "username", "nickname", "avatar_url").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, user := range users {
		profiles[user.ID] = user
	}
	return profiles, nil
}

// newPlayerDetail 座位附带昵称和头像
func newPlayerDetail(player Player, profiles map[uint64]auth.User) PlayerDetail {
	detail := PlayerDetail{Player: player, IsBot: player.IsBot()}
	if detail.IsBot {
		detail.Nickname = player.BotName
		return detail
	}
	profile := profiles[player.UserID]
	detail.Nickname = profile.Nickname
	if detail.Nickname == "" {
		detail.Nickname = profile.Username
	}
	detail.AvatarURL = profile.AvatarURL
	return detail
}

// PlayerView 玩家看到的座位, 不区分真人和人机, 也不暴露用户 ID
type PlayerView struct {
	Seat      int16  `json:"seat"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url"`
	Rank      int16  `json:"rank"`    // 结束时的名次, 0 表示没有名次
	IsSelf    bool   `json:"is_self"` // 是否为当前用户
}

// MatchView 玩家看到的对局
type MatchView struct {
	ID          PublicID     `json:"id" swaggertype:"string"` // 22 位 Base64URL 对局编号
	Mode        string       `json:"mode"`
	Status      string       `json:"status"`
	Phase       string       `json:"phase"`
	Round       int32        `json:"round"`
	PhaseEndsAt *time.Time   `json:"phase_ends_at"` // 当前阶段的截止时间, 不限时或已结束时为空
	Version     int64        `json:"version"`       // 越大越新, 客户端只采用 version 更大的推送
	ReleasedAt  *time.Time   `json:"released_at"`   // 玩家可以离开的时间, 为空表示还没释放
	Players     []PlayerView `json:"players"`       // 按座位号排序
	CreatedAt   time.Time    `json:"created_at"`
	FinishedAt  *time.Time   `json:"finished_at"`
	Summary     any          `json:"summary,omitempty" swaggertype:"object"` // 玩法提供的摘要, 只在对局记录中返回, 见 Summarizer
}

// View 以 viewerID 的视角查看对局
func (d *MatchDetail) View(viewerID uint64) MatchView {
	view := MatchView{
		ID:          d.PublicID,
		Mode:        d.Mode,
		Status:      d.Status,
		Phase:       d.Phase,
		Round:       d.Round,
		PhaseEndsAt: d.PhaseEndsAt,
		Version:     d.Version,
		ReleasedAt:  d.ReleasedAt,
		Players:     make([]PlayerView, len(d.Players)),
		CreatedAt:   d.CreatedAt,
		FinishedAt:  d.FinishedAt,
	}
	for i, player := range d.Players {
		view.Players[i] = PlayerView{
			Seat:      player.Seat,
			Nickname:  player.Nickname,
			AvatarURL: player.AvatarURL,
			Rank:      player.Rank,
			IsSelf:    !player.IsBot && player.UserID == viewerID,
		}
	}
	return view
}

// activeMatchSelectExpr 计算单条最新对局是否为进行中且未释放对局的 SQL 表达式
const activeMatchSelectExpr = "CASE WHEN m.status = ? AND m.released_at IS NULL THEN mp.match_id ELSE 0 END AS active_match_id"

// userMatchState 用户的最近一局和当前进行中的对局 ID
//
// 建局受 lockMatchUsers 串行保护且释放/结束不可逆, 对局 ID 严格递增, 因此只有用户最近的一局可能是进行中且未释放的。
type userMatchState struct {
	Latest   uint64
	Active   uint64
	PublicID PublicID // 最近一局的公开编号
}

// userMatchStateRow 查询用户对局状态时的扫描结构
type userMatchStateRow struct {
	UserID        uint64
	LatestMatchID uint64
	ActiveMatchID uint64
	PublicID      PublicID
}

// queryUserMatchState 一次索引点查同时获取用户的最近一局和进行中的对局, 避免遍历用户的全部历史对局
func queryUserMatchState(tx *gorm.DB, userID uint64) (userMatchState, error) {
	var row userMatchStateRow
	if err := tx.Raw(
		"SELECT mp.match_id AS latest_match_id, m.public_id, "+activeMatchSelectExpr+" "+
			"FROM (SELECT match_id FROM match_players WHERE user_id = ? ORDER BY match_id DESC LIMIT 1) mp "+
			"JOIN matches m ON m.id = mp.match_id",
		StatusPlaying, userID,
	).Scan(&row).Error; err != nil {
		return userMatchState{}, err
	}
	return userMatchState{Latest: row.LatestMatchID, Active: row.ActiveMatchID, PublicID: row.PublicID}, nil
}

// queryUserMatchStates 批量查询多个用户的最近一局和进行中的对局, 每人仅读取 1 条索引项和 1 次主键回表
func queryUserMatchStates(tx *gorm.DB, userIDs []uint64) (map[uint64]userMatchState, error) {
	states := make(map[uint64]userMatchState, len(userIDs))
	if len(userIDs) == 0 {
		return states, nil
	}
	unique := slices.Clone(userIDs)
	slices.Sort(unique)
	unique = slices.Compact(unique)

	args := make([]any, 0, 1+len(unique))
	args = append(args, StatusPlaying)
	for _, id := range unique {
		args = append(args, id)
	}

	var rows []userMatchStateRow
	if err := tx.Raw(buildUserMatchStatesSQL(len(unique)), args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		states[row.UserID] = userMatchState{Latest: row.LatestMatchID, Active: row.ActiveMatchID, PublicID: row.PublicID}
	}
	return states, nil
}

// buildUserMatchStatesSQL 构造批量 LATERAL 查询语句, count 必须大于 0
func buildUserMatchStatesSQL(count int) string {
	values := make([]string, count)
	for i := range values {
		values[i] = "(CAST(? AS BIGINT))"
	}
	return "SELECT u.user_id, mp.match_id AS latest_match_id, m.public_id, " + activeMatchSelectExpr + " " +
		"FROM (VALUES " + strings.Join(values, ", ") + ") AS u(user_id) " +
		"CROSS JOIN LATERAL (" +
		"SELECT match_id FROM match_players WHERE user_id = u.user_id ORDER BY match_id DESC LIMIT 1" +
		") mp " +
		"JOIN matches m ON m.id = mp.match_id"
}

// activeMatchID 用户正在进行中且还没释放的对局, 没有时为 0
func activeMatchID(tx *gorm.DB, userID uint64) (uint64, error) {
	state, err := queryUserMatchState(tx, userID)
	if err != nil {
		return 0, err
	}
	return state.Active, nil
}

// QueryCurrentMatch 获取用户正在进行中的对局, 没有时返回 nil
func QueryCurrentMatch(ctx context.Context, userID uint64) (*MatchView, error) {
	state, err := queryUserMatchState(db.DB(ctx), userID)
	if err != nil || state.Active == 0 {
		return nil, err
	}
	return QueryUserMatch(ctx, userID, state.PublicID)
}

// ForPlayer 按公开编号读取真人参与的对局, 对非参与者和不存在的对局返回同一错误。
func (m *Match) ForPlayer(tx *gorm.DB, userID uint64, id PublicID) error {
	if userID == 0 {
		return fault.NotFound(MatchNotFound)
	}
	err := tx.Where("public_id = ? AND id IN (SELECT match_id FROM match_players WHERE user_id = ?)", id, userID).Take(m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fault.NotFound(MatchNotFound)
	}
	return err
}

// QueryUserMatch 获取用户参与过的一局对局
func QueryUserMatch(ctx context.Context, userID uint64, id PublicID) (*MatchView, error) {
	var m Match
	if err := m.ForPlayer(db.DB(ctx), userID, id); err != nil {
		return nil, err
	}
	details, err := LoadDetails(db.DB(ctx), []Match{m})
	if err != nil {
		return nil, err
	}
	view := details[0].View(userID)
	return &view, nil
}

// QueryUserMatches 获取用户参与过的对局, 按开始时间从新到旧, 附带玩法的摘要
func QueryUserMatches(ctx context.Context, userID uint64, req *ListMatchesRequest) (int64, []MatchView, error) {
	offset := (req.Current - 1) * req.Size

	query := db.DB(ctx).Model(&Match{}).
		Where("id IN (SELECT match_id FROM match_players WHERE user_id = ?)", userID)
	if req.Status != "" {
		query = query.Where("status = ?", req.Status)
	}
	query = FilterMode(query, req.Prefix, req.Suffix)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	var matches []Match
	if err := query.Order("id DESC").Offset(offset).Limit(req.Size).Find(&matches).Error; err != nil {
		return 0, nil, err
	}
	details, err := LoadDetails(db.DB(ctx), matches)
	if err != nil {
		return 0, nil, err
	}
	views := make([]MatchView, len(details))
	for i := range details {
		views[i] = details[i].View(userID)
	}
	if err := attachSummaries(ctx, userID, details, views); err != nil {
		return 0, nil, err
	}
	return total, views, nil
}

// FilterMode 按玩法代码筛选对局: prefix 为冒号前的部分, 如 pve; suffix 为冒号后的部分, 如地图代码; 为空时不筛选
func FilterMode(query *gorm.DB, prefix, suffix string) *gorm.DB {
	if prefix != "" {
		query = query.Where("starts_with(mode, ?)", prefix+":")
	}
	if suffix != "" {
		query = query.Where("strpos(mode, ':') > 0 AND substr(mode, strpos(mode, ':') + 1) = ?", suffix)
	}
	return query
}

// attachSummaries 按玩法代码的前缀找到实现了 Summarizer 的提供者, 为对局附带摘要
func attachSummaries(ctx context.Context, viewerID uint64, details []MatchDetail, views []MatchView) error {
	ids := make(map[string][]uint64)
	for _, detail := range details {
		if prefix, _, ok := strings.Cut(detail.Mode, ":"); ok {
			ids[prefix] = append(ids[prefix], detail.ID)
		}
	}
	for prefix, matchIDs := range ids {
		summarizer, ok := providers[prefix].(Summarizer)
		if !ok {
			continue
		}
		summaries, err := summarizer.Summaries(ctx, viewerID, matchIDs)
		if err != nil {
			return err
		}
		for i := range views {
			if summary, ok := summaries[details[i].ID]; ok {
				views[i].Summary = summary
			}
		}
	}
	return nil
}
