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
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"gorm.io/gorm"
)

var factKey = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

func validKey(s string) bool { return len(s) <= 96 && factKey.MatchString(s) }

// Dependency 的 Key 须包含该提供方区分数据所需的全部维度，不含用户和当前时间。
type Dependency struct {
	Source string
	Key    string
}

// Reader 只提供本次执行的时间与数据，事实无需持有数据库连接。
type Reader interface {
	Now() time.Time
	lookup(Dependency) (SampleValue, error)
}

// Fact 的 P 为带表单标签的参数结构体，T 为实际值类型。回调不得修改参数。
type Fact[P any, T FactValue] struct {
	Key         string
	Label       string
	Category    string
	Description string
	Kind        Kind
	Choices     []string
	Scenes      []string
	// HideCurrent 隐藏实际值，适用于不应向玩家披露具体数据的事实。
	HideCurrent bool
	Collect     func(P) []Dependency
	Resolve     func(Reader, P) (T, error)
	// Describe 在编译时生成静态说明，仅依赖参数，不读取玩家数据或当前时间。
	Describe func(P) string
}

type Metadata struct {
	Key         string         `json:"key"`
	Label       string         `json:"label"`
	Category    string         `json:"category"`
	Description string         `json:"description"`
	Kind        Kind           `json:"kind"`
	Operators   []Operator     `json:"operators"`
	Choices     []string       `json:"choices,omitempty"`
	Scenes      []string       `json:"scenes,omitempty"`
	Fields      []params.Field `json:"fields"`
}

type definition struct {
	hideCurrent bool
	meta        Metadata
	schema      *params.Schema
	unsigned    map[string]bool
	bind        func(*step, json.RawMessage) error
}

// Registry 在启动时注册，开始并发编译后只读。各测试可使用独立的零值实例。
type Registry struct{ defs map[string]*definition }

func validateNames(names []string) {
	seen := map[string]bool{}
	for _, s := range names {
		if !validText(s) || strings.TrimSpace(s) == "" || seen[s] {
			panic("engine: invalid or duplicate name " + s)
		}
		seen[s] = true
	}
}

// Register 在启动时拒绝重复键、参数标签冲突和结果类型不匹配的定义。
func Register[P any, T FactValue](r *Registry, f Fact[P, T]) {
	if !validKey(f.Key) || r.defs[f.Key] != nil || strings.TrimSpace(f.Label) == "" || strings.TrimSpace(f.Category) == "" || f.Resolve == nil {
		panic("engine: invalid or duplicate fact " + f.Key)
	}
	var zero T
	var valid bool
	switch factValue(zero).(type) {
	case IntValue:
		valid = f.Kind == Integer || f.Kind == Money
	case BoolValue:
		valid = f.Kind == Boolean
	case TextValue:
		valid = f.Kind == String || f.Kind == Enum
	case TimeValue:
		valid = f.Kind == Timestamp
	case TextList:
		valid = f.Kind == Set
	}
	if !valid || (f.Kind == Enum) != (len(f.Choices) > 0) {
		panic("engine: invalid result type or choices for " + f.Key)
	}
	validateNames(f.Choices)
	validateNames(f.Scenes)
	schema := params.New[P](f.Key, params.Vocabulary{IntLists: true}, nil)
	fields := schema.Fields()
	unsigned := map[string]bool{}
	for i, field := range fields {
		sf := reflect.TypeFor[P]().Field(i)
		_, duplicate := unsigned[field.Key]
		if !sf.IsExported() || duplicate || field.Key == "" || field.Key == "-" || field.Label == "" {
			panic(fmt.Sprintf("engine: invalid field %s.%s", f.Key, sf.Name))
		}
		switch field.Type {
		case "string", "int", "bool", "string_list", "int_list":
		default:
			panic("engine: unsupported parameter type " + field.Type)
		}
		unsigned[field.Key] = sf.Type.Kind() == reflect.Uint64
	}
	d := &definition{
		hideCurrent: f.HideCurrent,
		meta: Metadata{Key: f.Key, Label: f.Label, Category: f.Category, Description: f.Description, Kind: f.Kind,
			Operators: slices.Clone(operators[f.Kind]), Choices: slices.Clone(f.Choices), Scenes: slices.Clone(f.Scenes), Fields: fields},
		schema: schema, unsigned: unsigned,
	}
	// 编译时绑定参数类型，执行和描述生成无需再次断言 *P。
	d.bind = func(s *step, raw json.RawMessage) error {
		path := s.path + "/params"
		var p P
		if len(raw) > 0 && json.Unmarshal(raw, &p) != nil {
			return problem("invalid_params", path, "参数格式或数值范围错误")
		}
		if err := params.ValidateStruct(&p); err != nil {
			return problem("invalid_params", path, err.Error())
		}
		if check, ok := any(&p).(ParamChecker); ok {
			if reason := check.CheckParams(); reason != "" {
				return problem("invalid_params", path, reason)
			}
		}
		s.validator, _ = any(&p).(params.Validator)
		if f.Collect != nil {
			s.deps = slices.Clone(f.Collect(p))
		}
		label := f.Label
		if f.Describe != nil {
			if custom := f.Describe(p); custom != "" {
				label = custom
			}
		}
		s.text = s.description(label)
		s.resolve = func(reader Reader) (Value, error) {
			v, err := f.Resolve(reader, p)
			if err != nil {
				return nil, err
			}
			return factValue(v), nil
		}
		return nil
	}
	if r.defs == nil {
		r.defs = make(map[string]*definition)
	}
	r.defs[f.Key] = d
}

func (d *definition) allows(scene string) bool {
	return len(d.meta.Scenes) == 0 || slices.Contains(d.meta.Scenes, scene)
}

// Catalog 为后台生成独立的表单快照，动态选项只在请求目录时查询。
func (r *Registry) Catalog(tx *gorm.DB, scene string) ([]Metadata, error) {
	result := make([]Metadata, 0, len(r.defs))
	for _, key := range slices.Sorted(maps.Keys(r.defs)) {
		d := r.defs[key]
		if !d.allows(scene) {
			continue
		}
		meta := d.meta
		meta.Operators = slices.Clone(meta.Operators)
		meta.Scenes = slices.Clone(meta.Scenes)
		meta.Choices = slices.Clone(meta.Choices)
		fields, err := d.schema.Form(tx)
		if err != nil {
			return nil, err
		}
		for i := range fields {
			fields[i].Options = slices.Clone(fields[i].Options)
		}
		meta.Fields = fields
		result = append(result, meta)
	}
	return result, nil
}
