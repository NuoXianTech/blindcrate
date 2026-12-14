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
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"gorm.io/gorm"
)

// InvalidError 条件配置不合法, Error 返回的提示可以直接展示
type InvalidError struct {
	Index  int // 第几个条件, 从 1 开始; 0 表示整个列表不合法, 如条件过多
	Reason string
}

func (e *InvalidError) Error() string {
	if e.Index == 0 {
		return e.Reason
	}
	return fmt.Sprintf(ConditionInvalid, e.Index, e.Reason)
}

// Kind 错误的类别, 见 fault
func (e *InvalidError) Kind() fault.Kind { return fault.KindInvalid }

// ScopeNamer 返回统计范围的展示名称, 如 "排位"、"码头仓库"
type ScopeNamer func(tx *gorm.DB, scope string) (string, error)

// definition 一种条件类型, 由 Register 生成
type definition struct {
	label       string
	description string
	schema      *params.Schema
	group       bool // 参数中有一组条件, 即条件组; 条件组里不能再放条件组
	check       func(tx *gorm.DB, userID uint64, decoded any) (*Progress, error)
	prefetch    func(tx *gorm.DB, plan *PrefetchPlan, decoded any) error
}

var (
	// definitions 已注册的条件类型, 只在启动前写入
	definitions = map[string]*definition{}
	// typeOrder 条件类型的注册顺序, 后台按这个顺序展示
	typeOrder []string
	// scopeNamers 统计范围类别 -> 展示名称, 只在启动前写入
	scopeNamers = map[string]ScopeNamer{}
)

// Register 注册一种条件类型, 需要在启动前调用; 类型为空、过长、重复或参数结构体有不支持的字段时 panic
//
// P 为参数结构体, 字段的 tag 见 params 包, 可用 input 引用可选值来源(如 currency、item、quality、scope、metric、period);
// P 的指针可以实现 params.Validator。check 只读, 不能有副作用, 返回的 Progress 不需要填 Type。
// 由拥有数据的模块在自己的 init 中注册, 如段位分的条件在 ranked、图鉴的条件在 codex。
func Register[P any](conditionType, label, description string, check func(tx *gorm.DB, userID uint64, decoded *P) (*Progress, error)) {
	if conditionType == "" || len(conditionType) > 32 {
		panic(fmt.Sprintf("condition: invalid type %q", conditionType))
	}
	if _, ok := definitions[conditionType]; ok {
		panic(fmt.Sprintf("condition: type %s already registered", conditionType))
	}
	schema := params.New[P](conditionType, params.Plain, nil)
	definitions[conditionType] = &definition{
		label:       label,
		description: description,
		schema:      schema,
		group:       slices.ContainsFunc(schema.Fields(), func(f params.Field) bool { return f.Type == KindConditions }),
		check: func(tx *gorm.DB, userID uint64, decoded any) (*Progress, error) {
			return check(tx, userID, decoded.(*P))
		},
	}
	typeOrder = append(typeOrder, conditionType)
}

// RegisterScopeNamer 为一类统计范围注册展示名称, 需要在启动前调用
//
// prefix 为统计范围中第一个冒号之前的部分, 如 mode、venue; 没有注册的类别直接展示统计范围本身。
func RegisterScopeNamer(prefix string, namer ScopeNamer) {
	if _, ok := scopeNamers[prefix]; ok {
		panic(fmt.Sprintf("condition: scope namer %s already registered", prefix))
	}
	scopeNamers[prefix] = namer
}

// Types 全部条件类型, 按注册顺序; 参数的表单描述带当前的可选值
func Types(tx *gorm.DB) ([]TypeView, error) {
	views := make([]TypeView, 0, len(typeOrder))
	for _, conditionType := range typeOrder {
		def := definitions[conditionType]
		fields, err := def.schema.Form(tx)
		if err != nil {
			return nil, err
		}
		views = append(views, TypeView{Type: conditionType, Label: def.label, Description: def.description, Fields: fields})
	}
	return views, nil
}

// Validate 保存配置前校验条件列表
//
// 配置不合法时返回 *InvalidError, 提示可以直接展示; 其他错误为查库失败等内部错误。
func Validate(tx *gorm.DB, conditions []Condition) error {
	if len(conditions) > maxConditions {
		return &InvalidError{Reason: TooManyConditions}
	}
	for i := range conditions {
		reason, err := validateOne(tx, &conditions[i])
		if err != nil {
			return err
		}
		if reason != "" {
			return &InvalidError{Index: i + 1, Reason: reason}
		}
	}
	return nil
}

// validateOne 校验一个条件, 返回不合法的原因
func validateOne(tx *gorm.DB, c *Condition) (string, error) {
	def, ok := definitions[c.Type]
	if !ok {
		return TypeNotFound, nil
	}
	_, problem, err := def.schema.Validate(tx, c.Params)
	switch {
	case err != nil:
		return "", err
	case problem == nil:
		return "", nil
	case problem.Malformed:
		return ParamsInvalid, nil
	}
	return problem.Reason, nil
}

// needsAutoPrepare 单次 Evaluate 包含多个条件或条件组时自动批量预取, 避免单对象多条件 N+1 查询
func needsAutoPrepare(conditions []Condition) bool {
	if len(conditions) > 1 {
		return true
	}
	if len(conditions) == 1 {
		if def, ok := definitions[conditions[0].Type]; ok && def.group {
			return true
		}
	}
	return false
}

// Evaluate 检查用户对每个条件的达成情况, 按条件的顺序返回, 用于展示进度
func Evaluate(tx *gorm.DB, userID uint64, conditions []Condition) ([]Progress, error) {
	if tx != nil && evalContextFor(tx, userID) == nil && needsAutoPrepare(conditions) {
		var err error
		if tx, err = Prepare(tx, userID, conditions); err != nil {
			return nil, err
		}
	}
	result := make([]Progress, 0, len(conditions))
	for i := range conditions {
		progress, err := evaluateOne(tx, userID, &conditions[i])
		if err != nil {
			return nil, err
		}
		result = append(result, *progress)
	}
	return result, nil
}

// EvaluateAll 检查用户对每个条件的达成情况, 同时返回是否全部满足
func EvaluateAll(tx *gorm.DB, userID uint64, conditions []Condition) ([]Progress, bool, error) {
	progress, err := Evaluate(tx, userID, conditions)
	if err != nil {
		return nil, false, err
	}
	allMet := true
	for _, p := range progress {
		if !p.Met {
			allMet = false
			break
		}
	}
	return progress, allMet, nil
}

// FirstUnmet 返回第一个未满足的条件, 全部满足时返回 nil, 用于入场等需要拦截的地方
func FirstUnmet(tx *gorm.DB, userID uint64, conditions []Condition) (*Progress, error) {
	// 尚未绑定 EvalContext 时附加惰性上下文用于去重同请求记忆项, 保留短路特性不提前查后续未触发条件
	if tx != nil && evalContextFor(tx, userID) == nil && len(conditions) > 1 {
		tx = attachEvalContext(tx, newEvalContext(userID, time.Now()))
	}
	for i := range conditions {
		progress, err := evaluateOne(tx, userID, &conditions[i])
		if err != nil {
			return nil, err
		}
		if !progress.Met {
			return progress, nil
		}
	}
	return nil, nil
}

// evaluateOne 检查一个条件; 配置在保存时已校验, 这里只解析参数, 已删除的参数字段忽略
func evaluateOne(tx *gorm.DB, userID uint64, c *Condition) (*Progress, error) {
	def, ok := definitions[c.Type]
	if !ok {
		return nil, fmt.Errorf("condition: unknown type %s", c.Type)
	}
	decoded, err := def.schema.Decode(c.Params, false)
	if err != nil {
		return nil, fmt.Errorf("condition: decode params of %s failed: %w", c.Type, err)
	}
	progress, err := def.check(tx, userID, decoded)
	if err != nil {
		return nil, err
	}
	progress.Type = c.Type
	return progress, nil
}

// ScopeName 统计范围的展示名称, 如 "排位"、"码头仓库"; 全部对局为空字符串, 没有注册展示名称的类别为统计范围本身
func ScopeName(tx *gorm.DB, scope string) (string, error) {
	if scope == stats.ScopeAll {
		return "", nil
	}
	prefix, _, _ := strings.Cut(scope, ":")
	namer, ok := scopeNamers[prefix]
	if !ok {
		return scope, nil
	}
	name, err := namer(tx, scope)
	if err != nil {
		return "", err
	}
	if name == "" {
		return scope, nil
	}
	return name, nil
}
