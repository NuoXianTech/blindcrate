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
	"slices"
	"strconv"
	"strings"
)

// Decision 用于写操作前的资格检查。仅在正常执行且未满足时返回失败原因。
type Decision struct {
	Met     bool     `json:"met"`
	Failure *Failure `json:"failure,omitempty"`
}

type Failure struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// Result 是完整的解释树。根节点路径为空字符串，所有路径都指向原始表达式。
type Result struct {
	Path string `json:"path"`
	Met  bool   `json:"met"`
	Text string `json:"text"`
	*GroupResult
	*FactResult
}

type GroupResult struct {
	Op       string    `json:"op"`
	Matched  int       `json:"matched"`
	Total    int       `json:"total"`
	Count    *int      `json:"count,omitempty"`
	Children []*Result `json:"children"`
}

type FactResult struct {
	Fact     string   `json:"fact"`
	Operator Operator `json:"operator"`
	Current  any      `json:"current,omitempty"`
	Value    any      `json:"value"`
}

// Report 只用于管理端调试。耗时包含子节点，读取记录不含用户标识、查询键或原始数据。
type Report struct {
	Result  *Result       `json:"result,omitempty"`
	Entries []*TraceEntry `json:"entries"`
}

type TraceEntry struct {
	Path      string      `json:"path"`
	ElapsedNS int64       `json:"elapsed_ns"`
	Cached    bool        `json:"cached"`
	Reads     []ReadTrace `json:"reads,omitempty"`
	Failed    bool        `json:"failed,omitempty"`
}

type ReadTrace struct {
	Source string `json:"source"`
	Cached bool   `json:"cached"`
}

var operatorLabels = map[Operator]string{
	Eq: "等于", Ne: "不等于", Gt: "大于", Gte: "至少", Lt: "小于", Lte: "至多", Between: "介于",
	In: "属于", NotIn: "不属于", Before: "早于", After: "晚于", Contains: "包含", ContainsAny: "包含任意一项", ContainsAll: "包含全部",
}

func (s *step) description() string {
	label := s.def.meta.Label
	if s.def.describe != nil {
		if custom := s.def.describe(s.params); custom != "" {
			label = custom
		}
	}
	if b, ok := s.node.Value.(bool); ok {
		if b == (s.node.Operator == Eq) {
			return label
		}
		return "不满足「" + label + "」"
	}
	value := fmt.Sprint(s.node.Value)
	if items, ok := s.node.Value.([]any); ok {
		parts := make([]string, len(items))
		for i, v := range items {
			parts[i] = fmt.Sprint(v)
		}
		sep := "、"
		if s.node.Operator == Between {
			sep = " 至 "
		}
		value = strings.Join(parts, sep)
	}
	return label + operatorLabels[s.node.Operator] + " " + value
}

// summary 只使用静态描述，短路跳过的分支不会因此触发数据加载。
func (s *step) summary() string {
	if s.def != nil {
		return s.description()
	}
	const maxItems = 3
	parts := make([]string, 0, maxItems)
	for i, child := range s.children {
		if i == maxItems {
			parts = append(parts, fmt.Sprintf("另有 %d 项", len(s.children)-i))
			break
		}
		parts = append(parts, child.summary())
	}
	msg := groupText(s.node) + "（" + strings.Join(parts, "，") + "）"
	const maxRunes = 180
	if runes := []rune(msg); len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return msg
}

func groupText(n *node) string {
	switch n.Op {
	case "and":
		if len(n.Children) == 0 {
			return "无条件限制"
		}
		return "满足全部条件"
	case "or":
		return "至少满足一项"
	case "none":
		return "所有条件均不满足"
	case "not":
		return "不满足子条件"
	case "at_least":
		return fmt.Sprintf("至少满足 %d 项", *n.Count)
	case "at_most":
		return fmt.Sprintf("至多满足 %d 项", *n.Count)
	case "exactly":
		return fmt.Sprintf("恰好满足 %d 项", *n.Count)
	default:
		panic("engine: invalid group")
	}
}

// 不向调用方泄露计划或会话持有的切片，超出安全范围的整数以十进制字符串返回。
func output(v any) any {
	switch x := v.(type) {
	case []any:
		return slices.Clone(x)
	case []string:
		return slices.Clone(x)
	case int64:
		if x > safeInteger || x < -safeInteger {
			return strconv.FormatInt(x, 10)
		}
	}
	return v
}
