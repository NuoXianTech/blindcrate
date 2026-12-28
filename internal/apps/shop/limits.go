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

package shop

import (
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"gorm.io/gorm"
)

// limitPeriod 一种限购和计数所在的统计周期
type limitPeriod struct {
	Type   string // 见 LimitTotal 等
	Label  string // 展示给玩家的名称
	Limit  int64
	Period string // 统计周期, 赛季限购在没有进行中的赛季时为空
}

// limitPeriods 商品设置了的限购; current 为 at 时进行中的赛季, 可以为空
func limitPeriods(it *Item, at time.Time, current *season.Season) []limitPeriod {
	var periods []limitPeriod
	if it.Limits.Total > 0 {
		periods = append(periods, limitPeriod{Type: LimitTotal, Label: "每人", Limit: it.Limits.Total, Period: stats.PeriodTotal})
	}
	if it.Limits.Daily > 0 {
		periods = append(periods, limitPeriod{Type: LimitDaily, Label: "每天", Limit: it.Limits.Daily, Period: stats.PeriodDay(at)})
	}
	if it.Limits.Season > 0 {
		lp := limitPeriod{Type: LimitSeason, Label: "每赛季", Limit: it.Limits.Season}
		if current != nil {
			lp.Period = season.Period(current.Code)
		}
		periods = append(periods, lp)
	}
	return periods
}

// checkLimits 加上本次购买的份数后不能超过任何一种限购; 赛季限购需要有进行中的赛季
func checkLimits(tx *gorm.DB, userID uint64, it *Item, quantity int64, at time.Time) error {
	var current *season.Season
	if it.Limits.Season > 0 {
		var err error
		if current, err = season.Current(tx, at); err != nil {
			return err
		}
		if current == nil {
			return fault.Forbidden(SeasonRequired)
		}
	}
	periods := limitPeriods(it, at, current)
	if len(periods) == 0 {
		return nil
	}
	metric := Metric(it.Code)
	keys := make([]stats.StatKey, len(periods))
	for i, lp := range periods {
		keys[i] = stats.StatKey{Scope: stats.ScopeAll, Period: lp.Period, Metric: metric}
	}
	boughtMap, err := stats.GetBatch(tx, userID, keys)
	if err != nil {
		return err
	}
	for i, lp := range periods {
		bought := boughtMap[keys[i]]
		if bought+quantity > lp.Limit {
			return fault.Forbidden(LimitReached, lp.Label, lp.Limit, bought)
		}
	}
	return nil
}
