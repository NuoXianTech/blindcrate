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

package venue

import (
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// ProfitCap 人机模式的一个每日收益上限和用户当天的净收益, 金额为出价货币的最小单位
type ProfitCap struct {
	Scope  string `json:"scope"` // 统计范围: mode:pve 为全局的上限, venue:<地图代码>:pve 为这张地图的上限
	Limit  int64  `json:"limit"`
	Profit int64  `json:"profit"` // 当天的净收益
}

// Reached 是否达到上限, 达到后当天的人机对局转为练习局
func (c ProfitCap) Reached() bool {
	return c.Profit >= c.Limit
}

// PracticeOnly 地图只能练习，或任一每日收益上限已达到。
func PracticeOnly(only bool, caps []ProfitCap) bool {
	if only {
		return true
	}
	for _, cap := range caps {
		if cap.Reached() {
			return true
		}
	}
	return false
}

// PveProfitCaps 用户在 at 当天的人机每日收益上限: 全局的上限和这张地图的上限, 按地图的出价货币计算; 为 0 的上限不限制, 不返回
func PveProfitCaps(tx *gorm.DB, userID uint64, v *Venue, at time.Time) ([]ProfitCap, error) {
	batch, err := pveProfitCapsBatch(tx, userID, []Venue{*v}, at)
	if err != nil {
		return nil, err
	}
	return batch[0], nil
}

// pveProfitCapsBatch 一次批量查询多张地图在 at 当天的人机每日收益上限, 避免列表接口按地图逐条查统计
func pveProfitCapsBatch(tx *gorm.DB, userID uint64, venues []Venue, at time.Time) ([][]ProfitCap, error) {
	result := make([][]ProfitCap, len(venues))
	if len(venues) == 0 {
		return result, nil
	}
	economySettings, err := settings.Economy.Get(db.TxContext(tx))
	if err != nil {
		return nil, err
	}
	globalLimit := int64(economySettings.PveDailyProfitCap)
	globalScope := stats.ScopeMode(ModePve)
	day := stats.PeriodDay(at)

	keys := make([]stats.StatKey, 0, len(venues)*2)
	for i := range venues {
		v := &venues[i]
		metric := stats.MetricProfit(v.BidCurrency)
		caps := make([]ProfitCap, 0, 2)
		if globalLimit != 0 {
			caps = append(caps, ProfitCap{Scope: globalScope, Limit: globalLimit})
			keys = append(keys, stats.StatKey{Scope: globalScope, Period: day, Metric: metric})
		}
		if v.Pve.DailyProfitCap != 0 {
			scope := stats.ScopeVenueMode(v.Code, ModePve)
			caps = append(caps, ProfitCap{Scope: scope, Limit: v.Pve.DailyProfitCap})
			keys = append(keys, stats.StatKey{Scope: scope, Period: day, Metric: metric})
		}
		result[i] = caps
	}
	if len(keys) == 0 {
		return result, nil
	}
	profits, err := stats.GetBatch(tx, userID, keys)
	if err != nil {
		return nil, err
	}
	for i := range venues {
		metric := stats.MetricProfit(venues[i].BidCurrency)
		for j := range result[i] {
			result[i][j].Profit = profits[stats.StatKey{Scope: result[i][j].Scope, Period: day, Metric: metric}]
		}
	}
	return result, nil
}
