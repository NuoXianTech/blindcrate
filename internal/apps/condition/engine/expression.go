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
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
)

const (
	MaxBytes    = 64 << 10
	MaxDepth    = 6
	MaxNodes    = 256
	MaxChildren = 32
	MaxValues   = 32
)

type Problem struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (p *Problem) Error() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

func (*Problem) Kind() fault.Kind { return fault.KindInvalid }

func problem(code, path, message string) *Problem {
	return &Problem{Code: code, Path: path, Message: message}
}

func pointer(path, key string) string {
	return path + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func index(path string, i int) string { return path + "/" + strconv.Itoa(i) }

// Expression 解析后只读，可在不同业务缓存间按值复制。零值无效。
type Expression struct{ node *node }

type node struct {
	Op       string                     `json:"op,omitempty"`
	Count    *int                       `json:"count,omitempty"`
	Children []*node                    `json:"children,omitzero"`
	Fact     string                     `json:"fact,omitempty"`
	Params   map[string]json.RawMessage `json:"params,omitempty"`
	Operator Operator                   `json:"operator,omitempty"`
	Value    json.RawMessage            `json:"value,omitempty"`
}

// Open 显式创建无条件限制的表达式。
func Open() Expression { return Expression{node: &node{Op: "and", Children: []*node{}}} }

func (d Expression) MarshalJSON() ([]byte, error) {
	if d.node == nil {
		return nil, problem("invalid_expression", "", "缺少条件表达式")
	}
	return json.Marshal(d.node)
}

func (d *Expression) UnmarshalJSON(data []byte) error {
	next, err := Parse(data)
	if err == nil {
		*d = next
	}
	return err
}

// Parse 只校验表达式结构。叶子的参数、比较方式与目标由注册表编译时校验。
func Parse(data []byte) (Expression, error) {
	if len(data) > MaxBytes {
		return Expression{}, problem("limit_exceeded", "", "条件表达式过大")
	}
	if !utf8.Valid(data) || !json.Valid(data) {
		return Expression{}, problem("invalid_expression", "", "需要合法的 JSON 表达式")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := checkJSON(dec, "", 0); err != nil {
		return Expression{}, err
	}
	budget := MaxNodes
	root, err := parseNode(data, "", 1, &budget)
	if err != nil {
		return Expression{}, err
	}
	expr := Expression{node: root}
	// HTML 特殊字符编码后最多占原来的六倍。保证通过校验的表达式能再次读入。
	if len(data) > MaxBytes/6 {
		encoded, err := expr.MarshalJSON()
		if err != nil {
			return Expression{}, err
		}
		if len(encoded) > MaxBytes {
			return Expression{}, problem("limit_exceeded", "", "编码后的条件表达式过大")
		}
	}
	return expr, nil
}

// 结构解码前检查所有对象的重复键和容器上限，包括尚未按事实类型解析的参数。
func checkJSON(dec *json.Decoder, path string, depth int) error {
	if depth > MaxDepth*2+4 {
		return problem("limit_exceeded", path, "JSON 嵌套过深")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for dec.More() {
			token, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok {
				return problem("invalid_expression", path, "字段名无效")
			}
			at := pointer(path, key)
			if seen[key] {
				return problem("duplicate_key", at, "字段重复")
			}
			seen[key] = true
			if err := checkJSON(dec, at, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for i := 0; dec.More(); i++ {
			if i >= max(MaxChildren, MaxValues) {
				return problem("limit_exceeded", path, "列表过长")
			}
			if err := checkJSON(dec, index(path, i), depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token()
	return err
}

func stringValue(raw json.RawMessage) (string, bool) {
	var v string
	ok := len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &v) == nil
	return v, ok
}

func only(obj map[string]json.RawMessage, path string, keys ...string) error {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(keys, k) {
			return problem("unknown_field", pointer(path, k), "不支持该字段")
		}
	}
	return nil
}

func parseNode(raw json.RawMessage, path string, depth int, budget *int) (*node, error) {
	if depth > MaxDepth || *budget <= 0 {
		return nil, problem("limit_exceeded", path, "条件嵌套过深或节点数量超限")
	}
	*budget--
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, problem("invalid_node", path, "条件必须是对象")
	}
	if _, group := obj["op"]; !group {
		if err := only(obj, path, "fact", "params", "operator", "value"); err != nil {
			return nil, err
		}
		fact, _ := stringValue(obj["fact"])
		if !validKey(fact) {
			return nil, problem("unknown_fact", path+"/fact", "事实名称格式错误")
		}
		op, _ := stringValue(obj["operator"])
		if op == "" {
			return nil, problem("invalid_operator", path+"/operator", "缺少比较运算符")
		}
		var params map[string]json.RawMessage
		if raw, exists := obj["params"]; exists && (json.Unmarshal(raw, &params) != nil || params == nil) {
			return nil, problem("invalid_params", path+"/params", "参数必须是对象")
		}
		if obj["value"] == nil || string(obj["value"]) == "null" {
			return nil, problem("invalid_value", path+"/value", "缺少比较目标")
		}
		return &node{Fact: fact, Params: params, Operator: Operator(op), Value: obj["value"]}, nil
	}
	if err := only(obj, path, "op", "children", "count"); err != nil {
		return nil, err
	}
	op, _ := stringValue(obj["op"])
	var children []json.RawMessage
	ok := json.Unmarshal(obj["children"], &children) == nil && children != nil
	n := len(children)
	if !ok || n > MaxChildren || (n == 0 && (depth != 1 || op != "and")) || (op == "not" && n != 1) {
		return nil, problem("invalid_group", path+"/children", "条件组的子项数量不正确")
	}
	group := &node{Op: op, Children: make([]*node, n)}
	switch op {
	case "and", "or", "not", "none":
		if _, found := obj["count"]; found {
			return nil, problem("invalid_group", path+"/count", "该组不能指定数量")
		}
	case "at_least", "at_most", "exactly":
		number := obj["count"]
		count, err := strconv.Atoi(string(number))
		if err != nil || count < 0 || count > n || (op == "at_least" && count == 0) {
			return nil, problem("invalid_group", path+"/count", "满足数量超出范围")
		}
		group.Count = &count
	default:
		return nil, problem("invalid_group", path+"/op", "未知的逻辑运算符")
	}
	for i, v := range children {
		child, err := parseNode(v, index(path+"/children", i), depth+1, budget)
		if err != nil {
			return nil, err
		}
		group.Children[i] = child
	}
	return group, nil
}
