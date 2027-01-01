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

package checkin

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
)

type daysParams struct {
	Period string `json:"period" label:"周期" input:"period" binding:"max=16"`
}

func (p daysParams) CheckParams() string { return condition.CheckPeriod(p.Period) }

func init() {
	condition.RegisterLookup(engine.Fact[daysParams, int64]{
		Key: "checkin.days", Label: "签到天数", Category: "签到", Kind: engine.Integer,
		Describe: func(p daysParams) string { return condition.PeriodText(p.Period) + "签到天数" },
	}, func(p daysParams) engine.Dependency {
		return condition.StatDependency(MetricCheckins, stats.ScopeAll, p.Period)
	})
}
