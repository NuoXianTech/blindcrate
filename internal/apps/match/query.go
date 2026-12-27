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
	"slices"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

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
