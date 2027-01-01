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

package auction

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"gorm.io/gorm"
)

func init() {
	condition.RegisterScalar("stats.win_streak", "当前连续胜利局数", "对局统计", engine.Integer, winStreak)
}

// 同一玩家不能同时参加多局。按对局 ID 倒序定位最近一局未获胜的正式对局，
// 使用 (user_id, match_id) 索引统计之后的胜局，练习和取消的对局不打断连胜。
func winStreak(req engine.Request) (int64, error) {
	games := func() *gorm.DB {
		return req.Tx.Table("match_players AS mp").
			Joins("JOIN matches m ON m.id = mp.match_id").
			Joins("JOIN auction_players ap ON ap.match_id = mp.match_id AND ap.seat = mp.seat").
			Where("mp.user_id = ? AND mp.user_id <> 0 AND m.status = ? AND NOT ap.is_practice", req.UserID, match.StatusFinished)
	}
	lastLoss := games().Select("mp.match_id").Where("mp.rank > 1").Order("mp.match_id DESC").Limit(1)
	var count int64
	err := games().Where("mp.rank = 1 AND mp.match_id > COALESCE((?), 0)", lastLoss).Count(&count).Error
	return count, err
}
