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
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"gorm.io/gorm"
)

// PlayerDetail 管理后台看到的座位, 附带真人的昵称和头像
type PlayerDetail struct {
	Player
	IsAgent   bool   `json:"is_agent"`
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
	detail := PlayerDetail{Player: player, IsAgent: player.AgentTokenID != 0, IsBot: player.IsBot()}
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
	Rank      int16  `json:"rank"` // 结束时的名次, 0 表示没有名次
	IsAgent   bool   `json:"is_agent"`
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
			IsAgent:   player.IsAgent,
			IsSelf:    !player.IsBot && player.UserID == viewerID,
		}
	}
	return view
}
