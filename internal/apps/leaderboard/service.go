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

package leaderboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

func init() {
	audit.RegisterAction(ActionLeaderboardCreate, "新建榜单")
	audit.RegisterAction(ActionLeaderboardUpdate, "修改榜单")
	audit.RegisterAction(ActionLeaderboardDelete, "删除榜单")
}

// codePattern 榜单代码, 小写字母、数字和下划线
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// Validate 保存前校验榜单, 名称和描述需已去掉首尾空白
//
// 配置不合法时返回的错误可以直接展示给管理员, 其他错误为查库失败等内部错误。
func Validate(tx *gorm.DB, b *Board) error {
	if !codePattern.MatchString(b.Code) {
		return fault.Invalid(CodeInvalid)
	}
	if n := utf8.RuneCountInString(b.Name); n < 1 || n > 64 {
		return fault.Invalid(NameInvalid)
	}
	if !stats.ValidScope(b.Scope) {
		return fault.Invalid(ScopeInvalid)
	}
	if b.Period != PeriodTotal && b.Period != PeriodDay && b.Period != PeriodSeason {
		return fault.Invalid(PeriodInvalid)
	}
	if b.Size < MinSize || b.Size > MaxSize {
		return fault.Invalid(SizeInvalid)
	}
	if b.MinMatches < 0 {
		return fault.Invalid(MinMatchesInvalid)
	}
	if b.Metric == MetricRating {
		if b.Scope != stats.ScopeAll || b.Period != PeriodSeason {
			return fault.Invalid(RatingBoardInvalid)
		}
		return nil
	}
	_, err := metricName(tx, b.Metric)
	return err
}

// QueryMetrics 可以排名的指标: 已注册的计数指标、段位分和每种货币的净收益
func QueryMetrics(ctx context.Context) ([]stats.Metric, error) {
	profits, err := stats.ProfitMetrics(db.DB(ctx))
	if err != nil {
		return nil, err
	}
	// 段位分排在计数指标之后、净收益之前
	metrics := append(stats.Metrics(), stats.Metric{Key: MetricRating, Label: ratingName})
	return append(metrics, profits...), nil
}

// metricName 指标的展示名称; 指标未注册或货币不存在时返回 MetricInvalid
func metricName(tx *gorm.DB, metric string) (string, error) {
	if metric == MetricRating {
		return ratingName, nil
	}
	name, ok, err := stats.MetricName(tx, metric)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fault.Invalid(MetricInvalid)
	}
	return name, nil
}

// statsPeriod 榜单在 now 时对应的统计周期, 如 total、day:2026-10-28、season:s1, 以及赛季榜单对应的赛季
//
// 还没有赛季时返回的周期为空。
func statsPeriod(tx *gorm.DB, period string, now time.Time) (string, *season.Season, error) {
	switch period {
	case PeriodDay:
		return stats.PeriodDay(now), nil, nil
	case PeriodSeason:
		latest, err := season.Latest(tx, now)
		if err != nil || latest == nil {
			return "", nil, err
		}
		return season.Period(latest.Code), latest, nil
	}
	return stats.PeriodTotal, nil, nil
}

// BoardView 玩家看到的榜单
type BoardView struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Metric      string `json:"metric"`
	MetricName  string `json:"metric_name"` // 指标的展示名称, 如 "胜利次数"
	Currency    string `json:"currency"`    // 指标为某种货币的净收益时为货币代码, 数值按该货币的最小单位计; 否则为空
	Scope       string `json:"scope"`
	ScopeName   string `json:"scope_name"` // 统计范围的展示名称, 全部对局为空
	Period      string `json:"period"`     // total、day 或 season
	Size        int32  `json:"size"`
	MinMatches  int64  `json:"min_matches"`
}

// Entry 榜单上的一个名次
type Entry struct {
	Rank      int64  `json:"rank"`
	Nickname  string `json:"nickname"` // 未设置昵称时为用户名
	AvatarURL string `json:"avatar_url"`
	Value     int64  `json:"value"`
	IsSelf    bool   `json:"is_self"`
}

// Mine 自己在榜单上的情况
type Mine struct {
	Rank  int64 `json:"rank"`  // 名次, 可能在前 N 名之外; 0 表示没有上榜(没有数据、局数不够或账号受限)
	Value int64 `json:"value"` // 自己的数值, 没有上榜也会返回
}

// BoardDetail 榜单的前 N 名和自己的名次
type BoardDetail struct {
	BoardView
	CurrentPeriod string  `json:"current_period"` // 当前的统计周期, 如 total、day:2026-10-28、season:s1; 赛季榜单还没有赛季时为空
	SeasonName    string  `json:"season_name"`    // 赛季榜单对应的赛季名称, 其他榜单为空
	SeasonEnded   bool    `json:"season_ended"`   // 赛季榜单对应的赛季已经结束, 名次不再变化
	Entries       []Entry `json:"entries"`        // 按名次排列, 最多 Size 名
	Mine          Mine    `json:"mine"`
}

// QueryBoards 获取启用的榜单, 按排序值排列
func QueryBoards(ctx context.Context) ([]BoardView, error) {
	tx := db.DB(ctx)
	var boards []Board
	if err := tx.Where("is_enabled = ?", true).Order("sort_order, id").Find(&boards).Error; err != nil {
		return nil, err
	}
	views := make([]BoardView, 0, len(boards))
	for i := range boards {
		view, err := newView(tx, &boards[i])
		if err != nil {
			return nil, err
		}
		views = append(views, *view)
	}
	return views, nil
}

// QueryBoard 获取启用的榜单的前 N 名和用户自己的名次
//
// 前 N 名、名次快照及快照外个人名次均缓存 CacheTTL; 自己已在前 N 名时直接复用前 N 名结果。
func QueryBoard(ctx context.Context, userID uint64, code string) (*BoardDetail, error) {
	tx := db.DB(ctx)
	var board Board
	if err := board.ExactCode(tx, code); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fault.NotFound(BoardNotFound)
		}
		return nil, err
	}
	if !board.IsEnabled {
		return nil, fault.NotFound(BoardNotFound)
	}
	view, err := newView(tx, &board)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	period, current, err := statsPeriod(tx, board.Period, now)
	if err != nil {
		return nil, err
	}
	w := window{period: period, season: current}
	detail := &BoardDetail{BoardView: *view, CurrentPeriod: period, Entries: []Entry{}}
	if current != nil {
		detail.SeasonName = current.Name
		detail.SeasonEnded = !now.Before(current.EndsAt)
	}
	if period == "" {
		return detail, nil
	}

	top, err := loadTop(ctx, &board, w)
	if err != nil {
		return nil, err
	}
	detail.Entries = make([]Entry, len(top))
	for i, row := range top {
		detail.Entries[i] = Entry{
			Rank:      int64(i + 1),
			Nickname:  row.Nickname,
			AvatarURL: row.AvatarURL,
			Value:     row.Value,
			IsSelf:    row.UserID == userID,
		}
	}
	if mine, ok := resolveMineFromTop(top, userID); ok {
		detail.Mine = mine
		return detail, nil
	}
	if detail.Mine, err = loadMine(ctx, &board, w, userID); err != nil {
		return nil, err
	}
	return detail, nil
}

// newView 榜单附带指标和统计范围的展示名称
func newView(tx *gorm.DB, b *Board) (*BoardView, error) {
	name, err := metricName(tx, b.Metric)
	if err != nil {
		// 货币被删除等原因导致指标失效时仍展示榜单, 名称用指标本身
		if err.Error() != MetricInvalid {
			return nil, err
		}
		name = b.Metric
	}
	scopeName, err := condition.ScopeName(tx, b.Scope)
	if err != nil {
		return nil, err
	}
	view := &BoardView{
		Code:        b.Code,
		Name:        b.Name,
		Description: b.Description,
		Metric:      b.Metric,
		MetricName:  name,
		Scope:       b.Scope,
		ScopeName:   scopeName,
		Period:      b.Period,
		Size:        b.Size,
		MinMatches:  b.MinMatches,
	}
	if code, ok := stats.ProfitCurrency(b.Metric); ok {
		view.Currency = code
	}
	return view, nil
}

// rankedRow 能上榜的一行统计, 缓存的也是这个结构
type rankedRow struct {
	UserID    uint64 `json:"user_id"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url"`
	Value     int64  `json:"value"`
}

// window 榜单在某个时刻对应的统计周期
type window struct {
	period string         // stats 的统计周期, 见 statsPeriod
	season *season.Season // 赛季榜单对应的赛季, 段位分榜单按它查询; 其他榜单为空
}

// cacheFlight 合并同一进程内的并发缓存回源, 避免缓存过期瞬间击穿数据库
var cacheFlight singleflight.Group

// doSingleflight 合并相同 key 的并发回源; 回源使用脱离调用方取消信号的超时上下文, 避免首个请求中断拖累其他等待者
func doSingleflight[T any](ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	ch := cacheFlight.DoChan(key, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), singleflightTimeout)
		defer cancel()
		return fn(sfCtx)
	})
	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			var zero T
			return zero, res.Err
		}
		return res.Val.(T), nil
	}
}

// boardCacheTag 生成榜单缓存的版本标识, 榜单修改或周期切换时自然失效
func boardCacheTag(b *Board, period string) string {
	return fmt.Sprintf("%s:%d:%s", b.Code, b.UpdatedAt.UnixMicro(), period)
}

// mineCacheKey 生成单个用户的个人名次缓存键
func mineCacheKey(tag string, userID uint64) string {
	return fmt.Sprintf("%s%s:%d", mineCacheKeyPrefix, tag, userID)
}

// resolveMineFromTop 若用户已出现在前 N 名结果中, 直接返回对应名次与数值
func resolveMineFromTop(top []rankedRow, userID uint64) (Mine, bool) {
	for i, row := range top {
		if row.UserID == userID {
			return Mine{Rank: int64(i + 1), Value: row.Value}, true
		}
	}
	return Mine{}, false
}

// rankSnapshotRow 构建名次快照时从数据库读取的精简行
type rankSnapshotRow struct {
	UserID    uint64
	Value     int64
	UpdatedAt time.Time
}

// rankCutoff 名次快照截断时最后一名的排序边界, 用于快照外用户的区间计数回退
type rankCutoff struct {
	Value     int64  `json:"value"`
	UpdatedNS int64  `json:"updated_ns"` // 达成时间(UTC 纳秒)
	UserID    uint64 `json:"user_id"`
}

// rankSnapshotMeta 名次快照哈希中的元信息
type rankSnapshotMeta struct {
	Complete bool        `json:"complete"`         // 是否覆盖了全部上榜玩家
	Count    int64       `json:"count"`            // 快照覆盖的人数
	Cutoff   *rankCutoff `json:"cutoff,omitempty"` // Complete 为 false 时记录第 Count 名的排序边界
}

// rankSnapshot 内存中的名次快照, 供并发回源的所有等待者直接读取
type rankSnapshot struct {
	meta    rankSnapshotMeta
	entries map[uint64]Mine
}

// newRankSnapshot 根据按名次排序的最多 limit+1 条行构造名次快照与截断点元信息
func newRankSnapshot(rows []rankSnapshotRow, limit int) *rankSnapshot {
	complete := len(rows) <= limit
	if !complete {
		rows = rows[:limit]
	}
	meta := rankSnapshotMeta{Complete: complete, Count: int64(len(rows))}
	if !complete && len(rows) > 0 {
		last := rows[len(rows)-1]
		meta.Cutoff = &rankCutoff{
			Value:     last.Value,
			UpdatedNS: last.UpdatedAt.UTC().UnixNano(),
			UserID:    last.UserID,
		}
	}
	entries := make(map[uint64]Mine, len(rows))
	for i, row := range rows {
		entries[row.UserID] = Mine{Rank: int64(i + 1), Value: row.Value}
	}
	return &rankSnapshot{meta: meta, entries: entries}
}

// encodeMine 将 Mine 编码为紧凑字符串 "<rank>:<value>", 减少 Redis 哈希与单键缓存的内存占用
func encodeMine(mine Mine) string {
	return strconv.FormatInt(mine.Rank, 10) + ":" + strconv.FormatInt(mine.Value, 10)
}

// decodeMine 解析 "<rank>:<value>" 格式的个人名次条目
func decodeMine(raw string) (Mine, bool) {
	rankStr, valStr, ok := strings.Cut(raw, ":")
	if !ok {
		return Mine{}, false
	}
	rank, err := strconv.ParseInt(rankStr, 10, 64)
	if err != nil || rank < 0 {
		return Mine{}, false
	}
	val, err := strconv.ParseInt(valStr, 10, 64)
	if err != nil {
		return Mine{}, false
	}
	return Mine{Rank: rank, Value: val}, true
}

// isAfterCutoff 判断指定行在榜单排序(value DESC, updated_at ASC, user_id ASC)上是否严格排在截断点之后
func isAfterCutoff(value int64, updatedAt time.Time, userID uint64, cutoff rankCutoff) bool {
	if value != cutoff.Value {
		return value < cutoff.Value
	}
	updatedNS := updatedAt.UTC().UnixNano()
	if updatedNS != cutoff.UpdatedNS {
		return updatedNS > cutoff.UpdatedNS
	}
	return userID > cutoff.UserID
}

// loadTop 获取前 N 名, 优先读缓存并用 singleflight 合并并发回源; 缓存读写失败时直接查库, 不影响结果
func loadTop(ctx context.Context, b *Board, w window) ([]rankedRow, error) {
	tag := boardCacheTag(b, w.period)
	key := topCacheKeyPrefix + tag
	if db.Redis != nil {
		raw, err := db.Redis.Get(ctx, key).Bytes()
		if err == nil {
			var rows []rankedRow
			if err := json.Unmarshal(raw, &rows); err == nil {
				return rows, nil
			}
		} else if !errors.Is(err, redis.Nil) {
			logger.WarnF(ctx, "[Leaderboard] read cache %s failed: %v", key, err)
		}
	}

	return doSingleflight(ctx, "top:"+tag, func(sfCtx context.Context) ([]rankedRow, error) {
		rows, err := queryTop(db.DB(sfCtx), b, w)
		if err != nil {
			return nil, err
		}
		if db.Redis != nil {
			if raw, err := json.Marshal(rows); err == nil {
				if err := db.Redis.Set(sfCtx, key, raw, CacheTTL).Err(); err != nil {
					logger.WarnF(sfCtx, "[Leaderboard] write cache %s failed: %v", key, err)
				}
			}
		}
		return rows, nil
	})
}

// loadMine 获取用户个人名次: 优先单 RTT 读名次快照哈希, 未命中时按快照完整度走未上榜缓存或截断区间回退
func loadMine(ctx context.Context, b *Board, w window, userID uint64) (Mine, error) {
	if db.Redis == nil {
		return queryMine(db.DB(ctx), b, w, userID, nil)
	}

	tag := boardCacheTag(b, w.period)
	ranksKey := ranksCacheKeyPrefix + tag
	userField := strconv.FormatUint(userID, 10)

	vals, err := db.Redis.HMGet(ctx, ranksKey, rankSnapshotMetaField, userField).Result()
	if err != nil {
		logger.WarnF(ctx, "[Leaderboard] read rank snapshot %s failed: %v", ranksKey, err)
		return queryMine(db.DB(ctx), b, w, userID, nil)
	}
	if len(vals) == 2 {
		if metaStr, ok := vals[0].(string); ok {
			var meta rankSnapshotMeta
			if err := json.Unmarshal([]byte(metaStr), &meta); err == nil {
				if entryStr, ok := vals[1].(string); ok {
					if mine, ok := decodeMine(entryStr); ok {
						return mine, nil
					}
				}
				return loadMineOutsideSnapshot(ctx, b, w, tag, userID, meta)
			}
		}
	}

	snap, err := loadRankSnapshot(ctx, b, w, tag, ranksKey)
	if err != nil {
		return Mine{}, err
	}
	if mine, ok := snap.entries[userID]; ok {
		return mine, nil
	}
	return loadMineOutsideSnapshot(ctx, b, w, tag, userID, snap.meta)
}

// loadRankSnapshot 在 singleflight 保护下构建并原子替换榜单名次快照哈希
func loadRankSnapshot(ctx context.Context, b *Board, w window, tag, ranksKey string) (*rankSnapshot, error) {
	return doSingleflight(ctx, "ranks:"+tag, func(sfCtx context.Context) (*rankSnapshot, error) {
		rows, err := queryRankSnapshotRows(db.DB(sfCtx), b, w, rankSnapshotLimit)
		if err != nil {
			return nil, err
		}
		snap := newRankSnapshot(rows, rankSnapshotLimit)
		writeRankSnapshot(sfCtx, ranksKey, snap)
		return snap, nil
	})
}

// queryRankSnapshotRows 按名次顺序拉取最多 limit+1 条合格记录的精简字段, 覆盖排序索引
func queryRankSnapshotRows(tx *gorm.DB, b *Board, w window, limit int) ([]rankSnapshotRow, error) {
	var rows []rankSnapshotRow
	if err := rankedQuery(tx, b, w).
		Select("r.user_id, r.value, r.updated_at").
		Order("r.value DESC, r.updated_at, r.user_id").
		Limit(limit + 1).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// writeRankSnapshot 用临时哈希分批 HSET + EXPIRE + RENAME 原子发布名次快照, 失败只记日志
func writeRankSnapshot(ctx context.Context, ranksKey string, snap *rankSnapshot) {
	if db.Redis == nil {
		return
	}
	metaJSON, err := json.Marshal(snap.meta)
	if err != nil {
		return
	}
	tmpKey := fmt.Sprintf("%s:tmp:%x", ranksKey, rand.Uint64())
	pipe := db.Redis.Pipeline()
	pipe.HSet(ctx, tmpKey, rankSnapshotMetaField, metaJSON)

	batch := make([]any, 0, rankSnapshotBatch*2)
	for userID, mine := range snap.entries {
		batch = append(batch, strconv.FormatUint(userID, 10), encodeMine(mine))
		if len(batch) >= rankSnapshotBatch*2 {
			pipe.HSet(ctx, tmpKey, batch...)
			batch = make([]any, 0, rankSnapshotBatch*2)
		}
	}
	if len(batch) > 0 {
		pipe.HSet(ctx, tmpKey, batch...)
	}
	pipe.Expire(ctx, tmpKey, CacheTTL)
	pipe.Rename(ctx, tmpKey, ranksKey)

	if _, err := pipe.Exec(ctx); err != nil {
		logger.WarnF(ctx, "[Leaderboard] write rank snapshot %s failed: %v", ranksKey, err)
		_ = db.Redis.Del(ctx, tmpKey).Err()
	}
}

// loadMineOutsideSnapshot 获取未出现在名次快照中的用户个人名次: 快照完整时直接点查原始值(Rank=0), 否则按截断点范围回退并缓存
func loadMineOutsideSnapshot(ctx context.Context, b *Board, w window, tag string, userID uint64, meta rankSnapshotMeta) (Mine, error) {
	key := mineCacheKey(tag, userID)
	if db.Redis != nil {
		raw, err := db.Redis.Get(ctx, key).Result()
		if err == nil {
			if mine, ok := decodeMine(raw); ok {
				return mine, nil
			}
		} else if !errors.Is(err, redis.Nil) {
			logger.WarnF(ctx, "[Leaderboard] read mine cache %s failed: %v", key, err)
		}
	}

	return doSingleflight(ctx, fmt.Sprintf("mine:%s:%d", tag, userID), func(sfCtx context.Context) (Mine, error) {
		var mine Mine
		if meta.Complete {
			val, err := queryUserValue(db.DB(sfCtx), b, w, userID)
			if err != nil {
				return Mine{}, err
			}
			mine = Mine{Value: val}
		} else {
			var err error
			mine, err = queryMine(db.DB(sfCtx), b, w, userID, &meta)
			if err != nil {
				return Mine{}, err
			}
		}
		if db.Redis != nil {
			if err := db.Redis.Set(sfCtx, key, encodeMine(mine), CacheTTL).Err(); err != nil {
				logger.WarnF(sfCtx, "[Leaderboard] write mine cache %s failed: %v", key, err)
			}
		}
		return mine, nil
	})
}

// source 榜单的数据, 每个用户一行(user_id、value、updated_at); qualified 为 true 时只保留完成了足够局数的
//
// 段位分榜单读赛季的段位分, 局数为计分的排位局数; 其他榜单读统计范围、周期和指标的统计, 局数为同一范围和周期内的对局数。
func source(tx *gorm.DB, b *Board, w window, qualified bool) *gorm.DB {
	if b.Metric == MetricRating {
		query := tx.Table("ranked_ratings").
			Select("user_id, rating AS value, updated_at").
			Where("season_id = ?", w.season.ID)
		if qualified && b.MinMatches > 0 {
			query = query.Where("matches >= ?", b.MinMatches)
		}
		return query
	}
	query := tx.Table("stats").
		Select("user_id, value, updated_at").
		Where("scope = ? AND period = ? AND metric = ?", b.Scope, w.period, b.Metric)
	if qualified && b.MinMatches > 0 {
		if b.Metric == stats.MetricMatches {
			query = query.Where("value >= ?", b.MinMatches)
		} else {
			query = query.Where(
				"EXISTS (SELECT 1 FROM stats AS played WHERE played.user_id = stats.user_id AND played.scope = stats.scope "+
					"AND played.period = stats.period AND played.metric = ? AND played.value >= ?)",
				stats.MetricMatches, b.MinMatches,
			)
		}
	}
	return query
}

// rankedQuery 能上榜的行, 别名为 r: 完成了足够的局数, 账号未停用、未封禁
func rankedQuery(tx *gorm.DB, b *Board, w window) *gorm.DB {
	return tx.Table("(?) AS r", source(tx, b, w, true)).
		Joins("JOIN users ON users.id = r.user_id").
		Where("users.is_disabled = FALSE AND (users.banned_until IS NULL OR users.banned_until <= NOW())")
}

// queryTop 查询前 N 名, 按数值从大到小, 同分时先达到的在前
func queryTop(tx *gorm.DB, b *Board, w window) ([]rankedRow, error) {
	var rows []struct {
		UserID    uint64
		Username  string
		Nickname  string
		AvatarURL string
		Value     int64
	}
	if err := rankedQuery(tx, b, w).
		Select("r.user_id, r.value, users.username, users.nickname, users.avatar_url").
		Order("r.value DESC, r.updated_at, r.user_id").
		Limit(int(b.Size)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]rankedRow, len(rows))
	for i, row := range rows {
		result[i] = rankedRow{UserID: row.UserID, Nickname: row.Nickname, AvatarURL: row.AvatarURL, Value: row.Value}
		if result[i].Nickname == "" {
			result[i].Nickname = row.Username
		}
	}
	return result, nil
}

// queryUserValue 按主键点查用户在榜单数据源中的原始数值, 无记录时返回 0
func queryUserValue(tx *gorm.DB, b *Board, w window, userID uint64) (int64, error) {
	var rows []struct {
		Value int64
	}
	if err := source(tx, b, w, false).Where("user_id = ?", userID).Limit(1).Scan(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].Value, nil
}

// queryMine 查询用户自己的数值和名次, 名次为排在自己前面的人数 + 1, 与 queryTop 的排序一致
//
// 当 snapshotMeta 含有截断点且用户排在截断点之后时, 只统计截断点与用户之间的区间人数并加上截断点基数, 跳过前 rankSnapshotLimit 名。
func queryMine(tx *gorm.DB, b *Board, w window, userID uint64, snapshotMeta *rankSnapshotMeta) (Mine, error) {
	var rows []struct {
		Value     int64
		UpdatedAt time.Time
	}
	if err := rankedQuery(tx, b, w).
		Select("r.value, r.updated_at").
		Where("r.user_id = ?", userID).
		Limit(1).Scan(&rows).Error; err != nil {
		return Mine{}, err
	}
	if len(rows) == 0 {
		// 没有上榜时仍返回自己的数值
		val, err := queryUserValue(tx, b, w, userID)
		if err != nil {
			return Mine{}, err
		}
		return Mine{Value: val}, nil
	}

	mine := rows[0]
	query := rankedQuery(tx, b, w).
		Where("r.value >= ?", mine.Value).
		Where("(r.value > ? OR (r.value = ? AND (r.updated_at < ? OR (r.updated_at = ? AND r.user_id < ?))))",
			mine.Value, mine.Value, mine.UpdatedAt, mine.UpdatedAt, userID)

	var base int64
	if snapshotMeta != nil && !snapshotMeta.Complete && snapshotMeta.Count > 0 && snapshotMeta.Cutoff != nil &&
		isAfterCutoff(mine.Value, mine.UpdatedAt, userID, *snapshotMeta.Cutoff) {
		cutoff := snapshotMeta.Cutoff
		cutoffTime := time.Unix(0, cutoff.UpdatedNS).UTC()
		query = query.
			Where("r.value <= ?", cutoff.Value).
			Where("(r.value < ? OR (r.value = ? AND (r.updated_at > ? OR (r.updated_at = ? AND r.user_id > ?))))",
				cutoff.Value, cutoff.Value, cutoffTime, cutoffTime, cutoff.UserID)
		base = snapshotMeta.Count
	}

	var ahead int64
	if err := query.Count(&ahead).Error; err != nil {
		return Mine{}, err
	}
	return Mine{Rank: base + ahead + 1, Value: mine.Value}, nil
}
