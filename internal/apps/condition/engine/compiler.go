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
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"gorm.io/gorm"
)

// Plan 不保存用户数据、运行时钟或连接。只读计划可随业务配置一起缓存。
type Plan struct {
	root   *step
	leaves []*step
	deps   []Dependency
}

type step struct {
	text      string
	path      string
	node      *node
	children  []*step
	def       *definition
	validator params.Validator
	resolve   func(Reader) (Value, error)
	target    Value
	match     predicate
	key       factInstance
	deps      []Dependency
}

// 同一事实的阈值和运算符不影响取值，跨计划复用时仍需区分注册表和参数。
type factInstance struct {
	def    *definition
	params string
}

func (p *Plan) Dependencies() []Dependency { return slices.Clone(p.deps) }

// Validate 是配置保存入口，统一检查规则及其引用的业务数据。
func (r *Registry) Validate(tx *gorm.DB, expr Expression, scene string) error {
	plan, err := r.Compile(expr, scene)
	if err != nil {
		return err
	}
	return plan.ValidateReferences(tx)
}

// Compile 检查所有分支。保存配置时还要在业务事务中调用 ValidateReferences。
func (r *Registry) Compile(expr Expression, scene string) (*Plan, error) {
	if expr.node == nil {
		return nil, problem("invalid_expression", "", "缺少条件表达式")
	}
	p := new(Plan)
	root, err := r.compileNode(expr.node, "", scene, p)
	if err != nil {
		return nil, err
	}
	p.root = root
	seen := map[Dependency]bool{}
	for _, s := range p.leaves {
		for _, dep := range s.deps {
			if dep.Source == "" {
				return nil, fmt.Errorf("engine: %s returned empty provider name", s.node.Fact)
			}
			if !seen[dep] {
				seen[dep] = true
				p.deps = append(p.deps, dep)
			}
		}
	}
	return p, nil
}

func (r *Registry) compileNode(n *node, path, scene string, p *Plan) (*step, error) {
	s := &step{node: n, path: path}
	if n.Op != "" {
		s.text = groupText(n)
		for i, child := range n.Children {
			next, err := r.compileNode(child, index(path+"/children", i), scene, p)
			if err != nil {
				return nil, err
			}
			s.children = append(s.children, next)
		}
		return s, nil
	}
	d := r.defs[n.Fact]
	if d == nil {
		return nil, problem("unknown_fact", path+"/fact", "事实未注册")
	}
	if !d.allows(scene) {
		return nil, problem("invalid_scene", path+"/fact", "当前场景不可用")
	}
	if !slices.Contains(d.meta.Operators, n.Operator) {
		return nil, problem("invalid_operator", path+"/operator", "该事实不支持此比较方式")
	}
	test, target := comparison(d.meta.Kind, n.Operator, n.Value, d.meta.Choices)
	if test == nil {
		return nil, problem("invalid_value", path+"/value", "目标类型、取值或区间不正确")
	}
	raw, err := d.decode(n.Params, path+"/params")
	if err != nil {
		return nil, err
	}
	s.def, s.target, s.match = d, target, test
	s.key = factInstance{def: d, params: string(raw)}
	if err := d.bind(s, raw); err != nil {
		return nil, err
	}
	p.leaves = append(p.leaves, s)
	return s, nil
}

// ParamChecker 校验参数之间的约束，不读数据库。引用检查另由 params.Validator 完成。
type ParamChecker interface {
	CheckParams() string
}

// 严格匹配字段名，避免 encoding/json 忽略大小写或将 null 解码成零值。
func (d *definition) decode(raw map[string]json.RawMessage, path string) (json.RawMessage, error) {
	values := make(map[string]json.RawMessage, len(raw))
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		if _, ok := d.unsigned[key]; !ok {
			return nil, problem("invalid_params", pointer(path, key), "未知参数")
		}
	}
	for _, field := range d.meta.Fields {
		v, exists := raw[field.Key]
		at := pointer(path, field.Key)
		if !exists {
			if field.Required {
				return nil, problem("invalid_params", at, "缺少必填参数")
			}
			continue
		}
		value, ok := paramValue(field.Type, v, d.unsigned[field.Key])
		if !ok {
			return nil, problem("invalid_params", at, "参数类型或取值不正确")
		}
		values[field.Key] = value
	}
	if len(values) == 0 {
		return nil, nil
	}
	return json.Marshal(values)
}

// 整数在这里从传输格式转为精确的十进制字面量，后续直接解码到注册的参数结构。
func paramValue(kind string, raw json.RawMessage, isUnsigned bool) (json.RawMessage, bool) {
	switch kind {
	case "int":
		if isUnsigned {
			n, ok := unsigned(raw)
			return strconv.AppendUint(nil, n, 10), ok
		}
		n, ok := integer(raw)
		return strconv.AppendInt(nil, n, 10), ok
	case "string":
		value, ok := stringValue(raw)
		if !ok {
			return nil, false
		}
		canonical, err := json.Marshal(value)
		return canonical, err == nil
	case "bool":
		_, ok := boolean(raw)
		return raw, ok
	case "int_list", "string_list":
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil || list == nil {
			return nil, false
		}
		element := strings.TrimSuffix(kind, "_list")
		for i, v := range list {
			item, ok := paramValue(element, v, false)
			if !ok {
				return nil, false
			}
			list[i] = item
		}
		result, err := json.Marshal(list)
		return result, err == nil
	}
	return nil, false
}

// ValidateReferences 只在配置写入时调用。已保存表达式的编译不必重新查询引用。
func (p *Plan) ValidateReferences(tx *gorm.DB) error {
	for _, s := range p.leaves {
		if validator := s.validator; validator != nil {
			reason, err := validator.Validate(tx)
			if err != nil {
				return err
			}
			if reason != "" {
				return problem("invalid_reference", s.path+"/params", reason)
			}
		}
	}
	return nil
}
