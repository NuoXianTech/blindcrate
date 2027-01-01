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
	"fmt"
	"strings"

	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

func init() {
	audit.RegisterAction(ActionVenueCreate, "新建地图")
	audit.RegisterAction(ActionVenueUpdate, "修改地图")
	audit.RegisterAction(ActionVenueDelete, "删除地图")
	audit.RegisterAction(ActionVenueRecalibrate, "重新推导地图")
	condition.RegisterScopeNamer("mode", modeScopeName)
	condition.RegisterScopeNamer("venue", venueScopeName)
	stats.RegisterScopeOptions(scopeOptions)
	upload.RegisterPurpose(ImagePurpose, true, false, 1280)
	upload.RegisterReference("venues", "image_url")
	wallet.RegisterCurrencyColumn("venues", "bid_currency")
	reward.RegisterBundleUsage("venues", "entry_cost")
	condition.RegisterCurrencyUsage("venues", "requirements")
	bot.RegisterPersonaUsage(func(tx *gorm.DB, persona string) (string, error) {
		using, err := UsingPersona(tx, persona)
		if err != nil || using == "" {
			return "", err
		}
		return fmt.Sprintf(PersonaInUse, using), nil
	})
}

// scopeOptions 统计范围的候选项: 每种模式、每张地图和地图的每种模式
func scopeOptions(tx *gorm.DB) ([]resource.Choice, error) {
	modes := []string{ModePve, ModeRanked}
	var options []resource.Choice
	for _, mode := range modes {
		options = append(options, resource.Choice{Value: resource.Code(stats.ScopeMode(mode)), Label: "全部" + modeNames[mode] + "对局"})
	}
	var venues []Venue
	if err := tx.Select("code", "name").Order("sort_order, id").Find(&venues).Error; err != nil {
		return nil, err
	}
	for _, v := range venues {
		options = append(options, resource.Choice{Value: resource.Code(stats.ScopeVenue(v.Code)), Label: v.Name})
		for _, mode := range modes {
			options = append(options, resource.Choice{Value: resource.Code(stats.ScopeVenueMode(v.Code, mode)), Label: v.Name + " " + modeNames[mode]})
		}
	}
	return options, nil
}

// ModeName 模式的展示名称, 如 "排位"; 未知的模式返回代码本身
func ModeName(mode string) string {
	if name, ok := modeNames[mode]; ok {
		return name
	}
	return mode
}

// modeScopeName 统计范围 mode:<模式> 的展示名称, 如 "排位"
func modeScopeName(_ *gorm.DB, scope string) (string, error) {
	return modeNames[strings.TrimPrefix(scope, "mode:")], nil
}

// venueScopeName 统计范围 venue:<代码> 和 venue:<代码>:<模式> 的展示名称, 如 "码头仓库"、"码头仓库·排位"
//
// 已删除的地图仍按原名称展示, 地图不存在时展示统计范围本身。
func venueScopeName(tx *gorm.DB, scope string) (string, error) {
	code, mode, hasMode := strings.Cut(strings.TrimPrefix(scope, "venue:"), ":")
	v, ok, err := CachedByCode(tx, code, true)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	name := v.Name
	if hasMode {
		name += "·" + ModeName(mode)
	}
	return name, nil
}
