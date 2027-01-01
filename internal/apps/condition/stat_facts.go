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

package condition

import (
	"fmt"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
)

func init() {
	engine.RegisterProvider(&Providers, "stats", loadStats)
}

// StatDependency 的周期是名称而非日期，跨天、跨周和切换赛季后可复用同一计划。
// 指标、统计范围和周期名称的合法字符均不包含斜线。
func StatDependency(metric, scope, period string) engine.Dependency {
	if period == "" {
		period = stats.PeriodTotal
	}
	return engine.Dependency{Source: "stats", Key: metric + "/" + scope + "/" + period}
}

func CheckPeriod(period string) string {
	if period != "" && !stats.HasPeriod(period) {
		return "未知统计周期"
	}
	return ""
}

func PeriodText(period string) string {
	if period == "" {
		period = stats.PeriodTotal
	}
	return stats.PeriodLabel(period)
}

func loadStats(req engine.Request, keys []string) (map[string]int64, error) {
	periods := make(map[string]string)
	query := make([]stats.StatKey, 0, len(keys))
	refs := make(map[string]stats.StatKey, len(keys))
	for _, k := range keys {
		metric, tail, ok := strings.Cut(k, "/")
		scope, name, found := strings.Cut(tail, "/")
		if !ok || !found || metric == "" || !stats.ValidScope(scope) {
			return nil, fmt.Errorf("condition: invalid statistic %q", k)
		}
		period, cached := periods[name]
		if !cached {
			value, known, err := stats.PeriodKey(req.Tx, name, req.Now)
			if err != nil {
				return nil, err
			}
			if !known {
				return nil, fmt.Errorf("condition: unknown period %q", name)
			}
			period = value
			periods[name] = period
		}
		if period == "" {
			continue
		}
		ref := stats.StatKey{Metric: metric, Scope: scope, Period: period}
		refs[k] = ref
		query = append(query, ref)
	}
	values, err := stats.GetBatch(req.Tx, req.UserID, query)
	if err != nil {
		return nil, err
	}
	result := make(map[string]int64, len(keys))
	for _, k := range keys {
		result[k] = values[refs[k]]
	}
	return result, nil
}
