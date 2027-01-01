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
	"context"
	"sync"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"gorm.io/gorm"
)

const (
	Entry    = "venue.entry"
	Purchase = "shop.purchase"
	Claim    = "mission.claim"
	Receive  = "mailbox.receive"
	Redeem   = "redeem.use"
)

// Rule 与业务配置一起缓存，只共享不可变的编译计划，不缓存玩家数据。
type Rule struct {
	expr  engine.Expression
	plans *sync.Map
}

func Open() Rule                            { return Rule{expr: engine.Open(), plans: new(sync.Map)} }
func (r Rule) MarshalJSON() ([]byte, error) { return r.expr.MarshalJSON() }
func (r *Rule) UnmarshalJSON(data []byte) error {
	expr, err := engine.Parse(data)
	if err != nil {
		return err
	}
	*r = Rule{expr: expr, plans: new(sync.Map)}
	return nil
}

func (r Rule) plan(scene string) (*engine.Plan, error) {
	if r.plans == nil {
		return nil, &engine.Problem{Code: "invalid_expression", Message: "缺少条件表达式"}
	}
	if cached, ok := r.plans.Load(scene); ok {
		return cached.(*engine.Plan), nil
	}
	plan, err := Facts.Compile(r.expr, scene)
	if err != nil {
		return nil, err
	}
	actual, _ := r.plans.LoadOrStore(scene, plan)
	return actual.(*engine.Plan), nil
}

func (r Rule) Validate(tx *gorm.DB, scene string) error {
	p, err := r.plan(scene)
	if err != nil {
		return err
	}
	if tx != nil {
		if pending, ok := tx.Statement.Context.Value(pendingKey{}).(*PendingReferences); ok {
			pending.plans = append(pending.plans, p)
			return nil
		}
	}
	return p.ValidateReferences(tx)
}

type pendingKey struct{}

// PendingReferences 只用于配置包事务。先编译本项，待同包的地图、商品和任务
// 全部写入后再校验引用，避免导入顺序影响结果。
type PendingReferences struct{ plans []*engine.Plan }

func (p *PendingReferences) Collect(tx *gorm.DB) *gorm.DB {
	return tx.WithContext(context.WithValue(tx.Statement.Context, pendingKey{}, p))
}

func (p *PendingReferences) Validate(tx *gorm.DB) error {
	for _, plan := range p.plans {
		if err := plan.ValidateReferences(tx); err != nil {
			return err
		}
	}
	return nil
}

// Check 每次新建事务内的读取快照，不能复用列表页的判定。
func (r Rule) Check(tx *gorm.DB, userID uint64, scene string, now time.Time) (engine.Decision, error) {
	p, err := r.plan(scene)
	if err != nil {
		return engine.Decision{}, err
	}
	return Providers.NewSession(engine.Request{Tx: tx, UserID: userID, Now: now}).Check(p)
}

// Batch 保持传入顺序，同一请求内顺序使用。
type Batch struct {
	session *engine.Session
	plans   []*engine.Plan
}

func Prepare(tx *gorm.DB, userID uint64, scene string, now time.Time, rules []Rule) (*Batch, error) {
	b := &Batch{session: Providers.NewSession(engine.Request{Tx: tx, UserID: userID, Now: now}), plans: make([]*engine.Plan, len(rules))}
	for i, r := range rules {
		p, err := r.plan(scene)
		if err != nil {
			return nil, err
		}
		b.plans[i] = p
	}
	if err := b.session.Prepare(b.plans...); err != nil {
		return nil, err
	}
	return b, nil
}
func (b *Batch) Explain(i int) (*engine.Result, error) { return b.session.Explain(b.plans[i]) }
func (b *Batch) Check(i int) (engine.Decision, error)  { return b.session.Check(b.plans[i]) }

// Rewrite 返回改名后的配置，原配置和已缓存的执行计划保持不变。
func (r Rule) Rewrite(fn func(input, value string) string) Rule {
	return Rule{expr: Facts.Rewrite(r.expr, fn), plans: new(sync.Map)}
}
