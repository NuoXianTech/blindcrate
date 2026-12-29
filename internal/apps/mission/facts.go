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

package mission

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"gorm.io/gorm"
)

type goalParams struct {
	Mission string `json:"mission" label:"任务" input:"mission" binding:"required,max=32"`
}

func (p goalParams) Validate(tx *gorm.DB) (string, error) {
	var count int64
	if err := tx.Model(&Mission{}).Where("code = ?", p.Mission).Count(&count).Error; err != nil {
		return "", err
	}
	if count == 0 {
		return MissionNotFound, nil
	}
	return "", nil
}

// 目标达成与是否满足领取条件分开，避免任务之间递归引用。
func goals(req engine.Request, codes []string) (map[string]bool, error) {
	var rows []Mission
	if err := req.Tx.Select("code", "scope", "cycle", "metric", "target").Where("is_enabled AND code IN ?", codes).Find(&rows).Error; err != nil {
		return nil, err
	}
	keys := make([]stats.StatKey, len(rows))
	for i, m := range rows {
		keys[i] = stats.StatKey{Scope: m.Scope, Metric: m.Metric, Period: Period(m.Cycle, req.Now)}
	}
	values, err := stats.GetBatch(req.Tx, req.UserID, keys)
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(codes))
	for _, code := range codes {
		result[code] = false
	}
	for i, m := range rows {
		result[m.Code] = values[keys[i]] >= m.Target
	}
	return result, nil
}

func init() {
	resource.Register(&resource.Default, "mission", resource.Source[resource.Code]{Namespace: cache.NamespaceMissions, List: func(tx *gorm.DB) ([]resource.Choice, error) {
		var rows []Mission
		if err := tx.Select("code", "name", "is_enabled").Order("sort_order, id").Find(&rows).Error; err != nil {
			return nil, err
		}
		options := make([]resource.Choice, len(rows))
		for i, m := range rows {
			options[i] = resource.Choice{Value: resource.Code(m.Code), Label: m.Name, Hint: m.Code, Disabled: !m.IsEnabled}
		}
		return options, nil
	}})
	engine.RegisterProvider(&condition.Providers, "mission", goals)
	condition.RegisterLookup(engine.Fact[goalParams, bool]{
		Key: "mission.completed", Label: "任务目标已达成", Category: "任务", Kind: engine.Boolean,
		Description: "当前周期达到启用任务的统计目标，无需领取奖励",
		Describe:    func(p goalParams) string { return "达成任务「" + p.Mission + "」的目标" },
	}, func(p goalParams) engine.Dependency { return engine.Dependency{Source: "mission", Key: p.Mission} })
}
