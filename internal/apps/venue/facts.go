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
	"errors"
	"fmt"
	"math/bits"

	"github.com/NuoXianTech/blindcrate/internal/cache"

	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

type matchFilter struct {
	Venue  string `json:"venue" label:"地图" input:"venue" help:"留空为全部地图" binding:"max=32"`
	Mode   string `json:"mode" label:"模式" options:"pve:人机,ranked:排位" help:"留空为全部模式" binding:"omitempty,oneof=pve ranked"`
	Period string `json:"period" label:"周期" input:"period" binding:"max=16"`
}

func (p matchFilter) scope() string {
	switch {
	case p.Venue != "" && p.Mode != "":
		return stats.ScopeVenueMode(p.Venue, p.Mode)
	case p.Venue != "":
		return stats.ScopeVenue(p.Venue)
	case p.Mode != "":
		return stats.ScopeMode(p.Mode)
	default:
		return stats.ScopeAll
	}
}

func (p matchFilter) CheckParams() string {
	return CheckStatFilter(p.Venue, p.Period)
}

// CheckStatFilter 单独校验地图代码，避免把模式后缀当作地图的一部分。
func CheckStatFilter(code, period string) string {
	if code != "" && !codePattern.MatchString(code) {
		return "地图代码格式错误"
	}
	return condition.CheckPeriod(period)
}

// 历史成绩在地图停用后仍有效，不根据当前开放状态过滤。
func (p matchFilter) Validate(tx *gorm.DB) (string, error) {
	return ValidateStatVenue(tx, p.Venue, "")
}

// ValidateStatVenue 检查指定地图是否存在，净收益还需匹配出价货币。
func ValidateStatVenue(tx *gorm.DB, code, currency string) (string, error) {
	if code == "" {
		return "", nil
	}
	var v Venue
	err := tx.Select("bid_currency").Where("code = ?", code).Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VenueNotFound, nil
	}
	if err != nil {
		return "", err
	}
	if currency != "" && currency != v.BidCurrency {
		return "统计货币与地图出价货币不一致", nil
	}
	return "", nil
}

func (p matchFilter) label() string {
	s := condition.PeriodText(p.Period)
	if p.Venue != "" {
		s += "「" + p.Venue + "」"
	}
	if p.Mode != "" {
		s += ModeName(p.Mode)
	}
	return s
}

func (p matchFilter) dep(metric string) engine.Dependency {
	return condition.StatDependency(metric, p.scope(), p.Period)
}

// RegisterMatchMetric 为按 MatchScopes 写入的计数指标生成地图、模式和周期参数。
func RegisterMatchMetric(metric string) {
	m := stats.FindMetric(metric)
	if m == nil {
		panic("venue: unknown metric " + metric)
	}
	condition.RegisterLookup(engine.Fact[matchFilter, int64]{
		Key: "stats." + metric, Label: m.Label, Category: "对局统计", Kind: engine.Integer,
		Describe: func(p matchFilter) string { return p.label() + m.Label },
	}, func(p matchFilter) engine.Dependency { return p.dep(metric) })
}

// 指定地图的条件必须显式选择地图，避免遗漏参数时统计全部对局。
type requiredVenueFilter struct {
	Venue  string `json:"venue" label:"地图" input:"venue" binding:"required,max=32"`
	Mode   string `json:"mode" label:"模式" options:"pve:人机,ranked:排位" help:"留空为全部模式" binding:"omitempty,oneof=pve ranked"`
	Period string `json:"period" label:"周期" input:"period" binding:"max=16"`
}

func (p requiredVenueFilter) CheckParams() string { return matchFilter(p).CheckParams() }

func (p requiredVenueFilter) Validate(tx *gorm.DB) (string, error) {
	return matchFilter(p).Validate(tx)
}

func registerVenueCount(metric, label, description string) {
	condition.RegisterLookup(engine.Fact[requiredVenueFilter, int64]{
		Key: "venue." + metric, Label: "指定地图" + label, Category: "地图统计",
		Kind: engine.Integer, Description: description,
		Describe: func(p requiredVenueFilter) string { return matchFilter(p).label() + label },
	}, func(p requiredVenueFilter) engine.Dependency { return matchFilter(p).dep(metric) })
}

type profitFilter struct {
	Venue    string `json:"venue" label:"地图" input:"venue" binding:"max=32"`
	Mode     string `json:"mode" label:"模式" options:"pve:人机,ranked:排位" binding:"omitempty,oneof=pve ranked"`
	Period   string `json:"period" label:"周期" input:"period" binding:"max=16"`
	Currency string `json:"currency" label:"货币" input:"currency" binding:"required,max=32"`
}

func (p profitFilter) filter() matchFilter {
	return matchFilter{Venue: p.Venue, Mode: p.Mode, Period: p.Period}
}
func (p profitFilter) CheckParams() string { return p.filter().CheckParams() }
func (p profitFilter) Validate(tx *gorm.DB) (string, error) {
	var c wallet.Currency
	err := c.Exact(tx, p.Currency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return wallet.CurrencyNotFound, nil
	}
	if err != nil {
		return "", err
	}
	return ValidateStatVenue(tx, p.Venue, p.Currency)
}

func winRate(r engine.Reader, p matchFilter) (int64, error) {
	matches, err := engine.Read[int64](r, p.dep(stats.MetricMatches))
	if err != nil {
		return 0, err
	}
	wins, err := engine.Read[int64](r, p.dep(stats.MetricWins))
	if err != nil {
		return 0, err
	}
	if wins < 0 || wins > matches {
		return 0, fmt.Errorf("venue: inconsistent wins %d / matches %d", wins, matches)
	}
	if matches == 0 {
		return 0, nil
	}
	// 使用基点向下取整，确保未达到门槛时不会因四舍五入通过。
	hi, lo := bits.Mul64(uint64(wins), 10000)
	rate, _ := bits.Div64(hi, lo, uint64(matches))
	return int64(rate), nil
}

func init() {
	resource.Register(&resource.Default, "venue", resource.Source[resource.Code]{KeyColumn: "code", Namespace: cache.NamespaceVenues, List: func(tx *gorm.DB) ([]resource.Choice, error) {
		var rows []Venue
		if err := tx.Select("code", "name", "is_enabled").Order("sort_order, id").Find(&rows).Error; err != nil {
			return nil, err
		}
		options := make([]resource.Choice, len(rows))
		for i, v := range rows {
			options[i] = resource.Choice{Value: resource.Code(v.Code), Label: v.Name, Hint: v.Code, Disabled: !v.IsEnabled}
		}
		return options, nil
	}})
	RegisterMatchMetric(stats.MetricMatches)
	RegisterMatchMetric(stats.MetricWins)
	registerVenueCount(stats.MetricMatches, "游玩次数", "统计在所选地图完成的对局数。")
	registerVenueCount(stats.MetricWins, "获胜次数", "统计在所选地图获得第 1 名的对局数。")
	RegisterMatchMetric(effect.MetricItemUsed)
	condition.RegisterLookup(engine.Fact[profitFilter, int64]{
		Key: "stats.profit", Label: "净收益", Category: "对局统计", Kind: engine.Money,
		Describe: func(p profitFilter) string { return p.filter().label() + p.Currency + " 净收益（最小单位）" },
	}, func(p profitFilter) engine.Dependency { return p.filter().dep(stats.MetricProfit(p.Currency)) })
	engine.Register(&condition.Facts, engine.Fact[matchFilter, int64]{
		Key: "stats.win_rate", Label: "胜率（基点）", Category: "对局统计", Kind: engine.Integer,
		Description: "10000 表示 100%，未完成对局时为 0，向下取整",
		Collect: func(p matchFilter) []engine.Dependency {
			return []engine.Dependency{p.dep(stats.MetricMatches), p.dep(stats.MetricWins)}
		},
		Resolve:  winRate,
		Describe: func(p matchFilter) string { return p.label() + "胜率（基点）" },
	})
}
