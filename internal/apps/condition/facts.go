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
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
)

// Facts 和 Providers 由拥有数据的业务模块在启动时注册，规则执行期间只读。
var (
	Facts     engine.Registry
	Providers engine.Providers
)

// RegisterLookup 将一个取值直接来自数据源的事实同时接入预取和按需读取。
func RegisterLookup[P any, T engine.FactValue](fact engine.Fact[P, T], dependency func(P) engine.Dependency) {
	if fact.Collect != nil || fact.Resolve != nil || dependency == nil {
		panic("condition: invalid lookup " + fact.Key)
	}
	fact.Collect = func(p P) []engine.Dependency { return []engine.Dependency{dependency(p)} }
	fact.Resolve = func(r engine.Reader, p P) (T, error) { return engine.Read[T](r, dependency(p)) }
	engine.Register(&Facts, fact)
}

// RegisterScalar 注册不带参数、每位玩家只有一个值的业务事实。
func RegisterScalar[T engine.FactValue](key, label, category string, kind engine.Kind, load func(engine.Request) (T, error)) {
	engine.RegisterProvider(&Providers, key, func(req engine.Request, _ []string) (map[string]T, error) {
		v, err := load(req)
		if err != nil {
			return nil, err
		}
		return map[string]T{"": v}, nil
	})
	RegisterLookup(engine.Fact[struct{}, T]{Key: key, Label: label, Category: category, Kind: kind},
		func(struct{}) engine.Dependency { return engine.Dependency{Source: key} })
}

type accountSnapshot struct {
	CreatedAt time.Time
	Verified  bool
}

func init() {
	const account = "account"
	engine.RegisterProvider(&Providers, account, func(req engine.Request, _ []string) (map[string]accountSnapshot, error) {
		var u auth.User
		if err := req.Tx.Select("created_at", "email_verified_at").Where("id = ?", req.UserID).Take(&u).Error; err != nil {
			return nil, err
		}
		return map[string]accountSnapshot{"": {CreatedAt: u.CreatedAt, Verified: u.EmailVerifiedAt != nil}}, nil
	})
	dep := engine.Dependency{Source: account}
	collect := func(struct{}) []engine.Dependency { return []engine.Dependency{dep} }
	engine.Register(&Facts, engine.Fact[struct{}, int64]{
		Key: "account.age_days", Label: "注册天数", Category: "账户", Kind: engine.Integer, Collect: collect,
		Resolve: func(r engine.Reader, _ struct{}) (int64, error) {
			u, err := engine.Read[accountSnapshot](r, dep)
			if err != nil {
				return 0, err
			}
			return max(0, int64(r.Now().Sub(u.CreatedAt)/(24*time.Hour))), nil
		},
	})
	engine.Register(&Facts, engine.Fact[struct{}, bool]{
		Key: "account.email_verified", Label: "已验证邮箱", Category: "账户", Kind: engine.Boolean, Collect: collect,
		Resolve: func(r engine.Reader, _ struct{}) (bool, error) {
			u, err := engine.Read[accountSnapshot](r, dep)
			return u.Verified, err
		},
	})
	engine.Register(&Facts, engine.Fact[timeWindowParams, bool]{
		Key: "time.window", Label: "时间窗口", Category: "时间", Kind: engine.Boolean,
		Resolve: func(r engine.Reader, p timeWindowParams) (bool, error) {
			w, reason := p.parse()
			if reason != "" {
				return false, fmt.Errorf("condition: %s", reason)
			}
			return w.contains(r.Now()), nil
		},
		Describe: func(p timeWindowParams) string { w, _ := p.parse(); return w.text() },
	})
	engine.Register(&Facts, engine.Fact[struct{}, string]{
		Key: "time.weekday", Label: "星期", Category: "时间", Kind: engine.Enum,
		Choices: []string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"},
		Resolve: func(r engine.Reader, _ struct{}) (string, error) {
			day := r.Now().In(schedule.Location).Weekday()
			return weekdayNames[(int(day)+6)%7+1], nil
		},
	})
}

func (p *timeWindowParams) CheckParams() string {
	_, reason := p.parse()
	return reason
}
