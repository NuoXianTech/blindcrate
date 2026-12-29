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

package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"gorm.io/gorm"
)

// Request 在一次求值期间保持不变。资产变化或事务切换后必须建立新会话。
type Request struct {
	Tx     *gorm.DB
	UserID uint64
	Now    time.Time
}

// Providers 在启动时注册，运行时只读。加载器必须为每个请求键显式提供值，
// 包括业务上应当按零值处理的记录。返回的快照在本次会话中只读。
type Providers struct {
	loaders map[string]loader
}

// Snapshot 同时保存不同来源的业务结构。每项保留提供方声明的 T，
// 即使值为 nil，Read[T] 也能检查读取类型。快照内的数据在会话中只读。
type Snapshot map[Dependency]SampleValue
type SampleValue interface{ snapshotValue() }
type sample[T any] struct{ value T }

func (sample[T]) snapshotValue()        {}
func Sample[T any](value T) SampleValue { return sample[T]{value} }

type loader func(Request, []string, Snapshot) error

func RegisterProvider[T any](p *Providers, source string, load func(Request, []string) (map[string]T, error)) {
	if source == "" || load == nil || p.loaders[source] != nil {
		panic("engine: invalid or duplicate provider " + source)
	}
	if p.loaders == nil {
		p.loaders = make(map[string]loader)
	}
	p.loaders[source] = func(req Request, keys []string, dest Snapshot) error {
		data, err := load(req, keys)
		if err != nil {
			return err
		}
		for _, key := range keys {
			v, ok := data[key]
			if !ok {
				return ErrMissingData
			}
			dest[Dependency{Source: source, Key: key}] = Sample(v)
		}
		return nil
	}
}

var (
	ErrMissingData = errors.New("engine: missing dependency")
	ErrInvalidPlan = errors.New("engine: invalid plan")
)

// Session 绑定单个用户、事务及时间。一个请求内顺序复用，不能跨协程共享。
// 不同会话可并发复用同一个计划和提供方目录。
type Session struct {
	request   Request
	providers *Providers
	data      Snapshot
	facts     map[factInstance]Value
}

func (p *Providers) NewSession(req Request) *Session {
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	return &Session{request: req, providers: p, data: make(Snapshot), facts: make(map[factInstance]Value)}
}

// NewSimulation 仅使用指定的快照。缺失数据直接返回错误，不访问真实提供方。
func NewSimulation(at time.Time, data Snapshot) *Session {
	return &Session{request: Request{Now: at}, data: maps.Clone(data), facts: make(map[factInstance]Value)}
}

// Prepare 合并多份计划的依赖，每个来源只读取尚未命中的键。出错时不发布部分结果。
func (s *Session) Prepare(plans ...*Plan) error {
	var sources []string
	groups := make(map[string][]string)
	// 暂存表兼作去重集合。所有来源成功后再一次性发布，避免首批加载重复复制。
	var pending Snapshot
	for _, plan := range plans {
		if plan == nil || plan.root == nil {
			return ErrInvalidPlan
		}
		for _, dep := range plan.deps {
			if _, ok := s.data[dep]; ok {
				continue
			}
			if pending == nil {
				pending = make(Snapshot)
			} else if _, ok := pending[dep]; ok {
				continue
			}
			pending[dep] = nil
			if _, ok := groups[dep.Source]; !ok {
				sources = append(sources, dep.Source)
			}
			groups[dep.Source] = append(groups[dep.Source], dep.Key)
		}
	}
	if len(sources) == 0 {
		return nil
	}
	for _, source := range sources {
		if err := s.load(source, groups[source], pending); err != nil {
			return err
		}
	}
	if len(s.data) == 0 {
		s.data = pending
	} else {
		maps.Copy(s.data, pending)
	}
	return nil
}

func (s *Session) load(source string, keys []string, dest Snapshot) error {
	if s.providers == nil || s.providers.loaders[source] == nil {
		return fmt.Errorf("%w: %s", ErrMissingData, source)
	}
	if err := s.providers.loaders[source](s.request, keys, dest); err != nil {
		return fmt.Errorf("engine: load %s: %w", source, err)
	}
	return nil
}

// Read 在数据源和事实之间检查实际类型，避免错误的提供方导致类型断言崩溃。
func Read[T any](reader Reader, dep Dependency) (T, error) {
	var zero T
	raw, err := reader.lookup(dep)
	if err != nil {
		return zero, err
	}
	v, ok := raw.(sample[T])
	if !ok {
		err := fmt.Errorf("engine: %s returned %T, expected %T", dep.Source, raw, zero)
		if r, ok := reader.(*factReader); ok {
			r.err = err
		}
		return zero, err
	}
	return v.value, nil
}

// 每个叶子只允许读取 Collect 声明的依赖，保证批量和按需取值使用相同的键。
type factReader struct {
	session *Session
	deps    []Dependency
	err     error
	trace   *TraceEntry
}

func (r *factReader) Now() time.Time { return r.session.request.Now }

func (r *factReader) lookup(dep Dependency) (SampleValue, error) {
	if r.err != nil {
		return nil, r.err
	}
	if !slices.Contains(r.deps, dep) {
		r.err = fmt.Errorf("engine: undeclared dependency %s", dep.Source)
		return nil, r.err
	}
	s := r.session
	_, hit := s.data[dep]
	if r.trace != nil {
		r.trace.Reads = append(r.trace.Reads, ReadTrace{Source: dep.Source, Cached: hit})
	}
	if !hit {
		r.err = s.load(dep.Source, []string{dep.Key}, s.data)
		if r.err != nil {
			return nil, r.err
		}
	}
	return s.data[dep], nil
}

func (s *Session) resolve(step *step, trace *TraceEntry) (Value, error) {
	if v, ok := s.facts[step.key]; ok {
		if trace != nil {
			trace.Cached = true
		}
		return v, nil
	}
	reader := &factReader{session: s, deps: step.deps, trace: trace}
	v, err := step.resolve(reader)
	if reader.err != nil {
		return nil, reader.err
	}
	if err != nil {
		return nil, err
	}
	if text, ok := v.(TextValue); step.def.meta.Kind == Enum && (!ok || !slices.Contains(step.def.meta.Choices, string(text))) {
		return nil, fmt.Errorf("engine: invalid enum result for %s", step.node.Fact)
	}
	s.facts[step.key] = v
	return v, nil
}
