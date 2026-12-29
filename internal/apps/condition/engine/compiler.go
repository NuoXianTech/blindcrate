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
	path     string
	node     *node
	children []*step
	def      *definition
	params   any
	match    predicate
	key      factInstance
	deps     []Dependency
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
		if s.def.collect == nil {
			continue
		}
		s.deps = slices.Clone(s.def.collect(s.params))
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
	test := comparison(d.meta.Kind, n.Operator, n.Value, d.meta.Choices)
	if test == nil {
		return nil, problem("invalid_value", path+"/value", "目标类型、取值或区间不正确")
	}
	decoded, err := d.decode(n.Params, path+"/params")
	if err != nil {
		return nil, err
	}
	s.def, s.params, s.match = d, decoded, test
	s.key.def = d
	if len(n.Params) > 0 {
		raw, err := json.Marshal(n.Params)
		if err != nil {
			return nil, err
		}
		s.key.params = string(raw)
	}
	p.leaves = append(p.leaves, s)
	return s, nil
}

// ParamChecker 校验参数之间的约束，不读数据库。引用检查另由 params.Validator 完成。
type ParamChecker interface {
	CheckParams() string
}

// 严格匹配字段名，避免 encoding/json 忽略大小写或将 null 解码成零值。
func (d *definition) decode(raw map[string]any, path string) (any, error) {
	values := make(map[string]any, len(raw))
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
	decoded, err := d.schema.DecodeMap(values, true)
	if err != nil {
		return nil, problem("invalid_params", path, "参数格式或数值范围错误")
	}
	if err := params.ValidateStruct(decoded); err != nil {
		return nil, problem("invalid_params", path, err.Error())
	}
	if check, ok := decoded.(ParamChecker); ok {
		if reason := check.CheckParams(); reason != "" {
			return nil, problem("invalid_params", path, reason)
		}
	}
	return decoded, nil
}

func paramValue(kind string, v any, isUnsigned bool) (any, bool) {
	switch kind {
	case "int":
		if isUnsigned {
			return unsigned(v)
		}
		return integer(v)
	case "string":
		s, ok := v.(string)
		return s, ok
	case "bool":
		b, ok := v.(bool)
		return b, ok
	case "int_list", "string_list":
		list, ok := v.([]any)
		if !ok {
			return nil, false
		}
		result := make([]any, len(list))
		for i, item := range list {
			if kind == "int_list" {
				result[i], ok = integer(item)
			} else {
				result[i], ok = item.(string)
			}
			if !ok {
				return nil, false
			}
		}
		return result, true
	}
	return nil, false
}

// ValidateReferences 只在配置写入时调用。已保存表达式的编译不必重新查询引用。
func (p *Plan) ValidateReferences(tx *gorm.DB) error {
	for _, s := range p.leaves {
		if validator, ok := s.params.(params.Validator); ok {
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
