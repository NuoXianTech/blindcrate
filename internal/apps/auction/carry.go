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
	"context"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// carryOf 玩家在地图 v 的带入资金: 选过的金额, 没选过时为上限, 限制在 [起拍价, 上限] 内
func carryOf(tx *gorm.DB, userID uint64, v *venue.Venue) (int64, error) {
	rule := &v.Auction
	var prefs []CarryPreference
	if err := tx.Where("user_id = ? AND venue = ?", userID, v.Code).Limit(1).Find(&prefs).Error; err != nil {
		return 0, err
	}
	if len(prefs) == 0 {
		return rule.MaxCarry, nil
	}
	return min(max(prefs[0].Amount, rule.StartPrice), rule.MaxCarry), nil
}

// CarryRequest 选择在一张地图的带入金额
type CarryRequest struct {
	Venue  string `json:"venue" binding:"required,max=32"` // 地图代码
	Amount int64  `json:"amount" binding:"min=0"`          // 超出 [起拍价, 带入资金上限] 时按边界
}

// SetCarry 保存玩家在一张地图的带入金额, 之后准入时按它冻结; 地图之后调整了上限时按新的上限截断
//
// 地图不存在或已关闭时返回 venue.VenueDisabled。
func SetCarry(ctx context.Context, userID uint64, req *CarryRequest) (*CarryPreference, error) {
	tx := db.DB(ctx)
	v, ok, err := venue.CachedByCode(tx, req.Venue, false)
	if err != nil {
		return nil, err
	}
	if !ok || !v.IsEnabled {
		return nil, fault.NotFound(venue.VenueDisabled)
	}
	pref := &CarryPreference{UserID: userID, Venue: v.Code, Amount: min(max(req.Amount, v.Auction.StartPrice), v.Auction.MaxCarry)}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "venue"}},
		DoUpdates: clause.AssignmentColumns([]string{"amount", "updated_at"}),
	}).Create(pref).Error; err != nil {
		return nil, err
	}
	return pref, nil
}

// QueryCarry 用户在各地图选的带入金额, 按地图代码
func QueryCarry(ctx context.Context, userID uint64) ([]CarryPreference, error) {
	prefs := []CarryPreference{}
	if err := db.DB(ctx).Where("user_id = ?", userID).Order("venue").Find(&prefs).Error; err != nil {
		return nil, err
	}
	return prefs, nil
}
