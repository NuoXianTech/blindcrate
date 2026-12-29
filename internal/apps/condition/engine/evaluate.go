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
	"fmt"
	"time"
)

// EvalError 保留底层错误供日志和 errors.Is 使用，不能将其视为条件未满足。
type EvalError struct {
	Path string
	Err  error
}

func (e *EvalError) Error() string { return fmt.Sprintf("engine: evaluate %q: %v", e.Path, e.Err) }
func (e *EvalError) Unwrap() error { return e.Err }

// Check 按需加载，结果确定即停。and 定位到首个失败项，其他组返回该组的约束。
func (s *Session) Check(plan *Plan) (Decision, error) {
	if plan == nil || plan.root == nil {
		return Decision{}, ErrInvalidPlan
	}
	ev := evaluation{session: s}
	result, err := ev.visit(plan.root)
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{Met: result.Met}
	if !result.Met {
		decision.Failure = &Failure{Path: result.Path, Text: ev.failed.summary()}
	}
	return decision, nil
}

func (s *Session) Explain(plan *Plan) (*Result, error) {
	if err := s.Prepare(plan); err != nil {
		return nil, err
	}
	ev := evaluation{session: s, full: true}
	return ev.visit(plan.root)
}

// ExplainAll 按传入顺序返回完整结果。先跨计划合并依赖，出错时不返回部分结果。
func (s *Session) ExplainAll(plans ...*Plan) ([]*Result, error) {
	if err := s.Prepare(plans...); err != nil {
		return nil, err
	}
	ev := evaluation{session: s, full: true}
	results := make([]*Result, len(plans))
	for i, p := range plans {
		result, err := ev.visit(p.root)
		if err != nil {
			return nil, fmt.Errorf("engine: plan %d: %w", i, err)
		}
		results[i] = result
	}
	return results, nil
}

// Trace 遍历所有分支，按需读取以标明每次加载的触发位置。执行失败仍可查看已访问节点。
func (s *Session) Trace(plan *Plan) (*Report, error) {
	if plan == nil || plan.root == nil {
		return nil, ErrInvalidPlan
	}
	report := new(Report)
	ev := evaluation{session: s, full: true, report: report}
	result, err := ev.visit(plan.root)
	report.Result = result
	return report, err
}

type evaluation struct {
	session *Session
	full    bool
	report  *Report
	failed  *step // Check 当前失败原因，父组可以用自身约束替换它
}

func (ev *evaluation) visit(s *step) (result *Result, err error) {
	var entry *TraceEntry
	if ev.report != nil {
		start := time.Now()
		entry = &TraceEntry{Path: s.path}
		ev.report.Entries = append(ev.report.Entries, entry)
		defer func() {
			entry.ElapsedNS = time.Since(start).Nanoseconds()
			entry.Failed = err != nil
		}()
	}
	if s.def == nil {
		return ev.group(s)
	}
	actual, err := ev.session.resolve(s, entry)
	if err != nil {
		return nil, &EvalError{Path: s.path, Err: err}
	}
	result = &Result{Path: s.path, Met: s.match(actual)}
	if ev.full {
		result.Text = s.description()
		result.FactResult = &FactResult{Fact: s.node.Fact, Operator: s.node.Operator, Value: output(s.node.Value)}
		if !s.def.hideCurrent {
			result.Current = output(actual)
		}
	} else if !result.Met {
		ev.failed = s
	}
	return result, nil
}

// 逻辑组统一为满足数量的闭区间。not 的单子项约束已由解析器检查。
func bounds(n *node) (int, int) {
	total := len(n.Children)
	switch n.Op {
	case "and":
		return total, total
	case "or":
		return 1, total
	case "not", "none":
		return 0, 0
	case "at_least":
		return *n.Count, total
	case "at_most":
		return 0, *n.Count
	case "exactly":
		return *n.Count, *n.Count
	default:
		panic("engine: invalid group")
	}
}

func (ev *evaluation) group(s *step) (*Result, error) {
	n := s.node
	low, high := bounds(n)
	total := len(s.children)
	matched := 0
	result := &Result{Path: s.path}
	if ev.full {
		result.GroupResult = &GroupResult{Op: n.Op, Total: total, Children: make([]*Result, 0, total)}
		if n.Count != nil {
			count := *n.Count
			result.Count = &count
		}
	}
	for i, child := range s.children {
		if !ev.full {
			// 最少已有 matched 项，最多还可以全部命中。
			possible := matched + total - i
			if matched > high || possible < low || matched >= low && possible <= high {
				break
			}
		}
		r, err := ev.visit(child)
		if err != nil {
			return nil, err
		}
		if r.Met {
			matched++
		} else if !ev.full && n.Op == "and" {
			return r, nil
		}
		if ev.full {
			result.Children = append(result.Children, r)
		}
	}
	result.Met = matched >= low && matched <= high
	if ev.full {
		result.Matched = matched
		result.Text = groupText(n)
	} else if !result.Met {
		ev.failed = s
	}
	return result, nil
}
