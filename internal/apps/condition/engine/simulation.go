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

// Package engine 提供条件表达式的严格解析、事实注册和计划编译。
package engine

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"
)

// Simulate 使用叶子路径对应的当前值执行原计划。不会调用事实解析器或读取玩家数据。
func (p *Plan) Simulate(values map[string]json.RawMessage) (*Report, error) {
	if p == nil || p.root == nil {
		return nil, ErrInvalidPlan
	}
	session := NewSimulation(time.Time{}, nil)
	for _, leaf := range p.leaves {
		raw, ok := values[leaf.path]
		if !ok {
			return nil, problem("missing_current", leaf.path, "缺少模拟值")
		}
		current, ok := simulatedValue(leaf.def.meta, raw)
		if !ok {
			return nil, problem("invalid_current", leaf.path, "模拟值类型或取值错误")
		}
		if prior, exists := session.facts[leaf.key]; exists && !sameValue(prior, current) {
			return nil, problem("invalid_current", leaf.path, "同一条件及参数的模拟值必须一致")
		}
		session.facts[leaf.key] = current
	}
	if len(values) != len(p.leaves) {
		return nil, problem("invalid_current", "", "存在多余的模拟值")
	}
	return session.Trace(p)
}

func sameValue(a, b Value) bool {
	switch v := a.(type) {
	case TextList:
		w, ok := b.(TextList)
		return ok && slices.Equal(v, w)
	case TimeValue:
		w, ok := b.(TimeValue)
		return ok && v.Equal(w.Time)
	default:
		return a == b
	}
}

func simulatedValue(meta Metadata, raw json.RawMessage) (Value, bool) {
	raw = bytes.TrimSpace(raw)
	if !json.Valid(raw) {
		return nil, false
	}
	switch meta.Kind {
	case Integer, Money:
		n, ok := integer(raw)
		return IntValue(n), ok
	case Boolean:
		return boolean(raw)
	case Timestamp:
		v, ok := instant(raw)
		return TimeValue{Time: v.Time}, ok
	case String, Enum:
		s, ok := stringValue(raw)
		return TextValue(s), ok && len([]rune(s)) <= 256 && (meta.Kind != Enum || slices.Contains(meta.Choices, s))
	case Set:
		result, ok := texts(raw, true, nil)
		slices.Sort(result)
		return result, ok
	}
	return nil, false
}
