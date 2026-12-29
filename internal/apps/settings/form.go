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

package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"

	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
)

// Field 设置项的描述, 后台据此自动生成表单; 写法见 params 包, 另支持 source、secret、public 三个 tag
type Field struct {
	params.Field
	Source string `json:"source,omitempty"` // 动态选项来源，管理端按需查询
	Secret bool   `json:"secret"`           // 密钥, 加密保存, 后台不回显
	Public bool   `json:"public"`           // 可以公开给前端
	index  int
}

type scopeField interface {
	Mode() resource.Mode
	Validate(*resource.Registry, *gorm.DB, string) error
}

// vocabulary 设置组可以使用的写法
var vocabulary = params.Vocabulary{
	Units:    []string{params.UnitBasisPoints, params.UnitSecond, params.UnitMillisecond},
	IntLists: true,
	Tags:     []string{"source", "secret", "public"},
}

// Category 设置组的分类
type Category struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Group 注册设置组时的定义
type Group[T any] struct {
	Key         string    // 小写字母、数字和下划线, 改名会丢失已保存的值
	Label       string    // 后台展示的名称
	Description string    // 后台展示的说明
	Category    string    // CategorySystem 或 CategoryGame
	Sort        int       // 同一分类中从小到大排列
	Defaults    func() *T // 默认值, 未保存过的设置组和新加的字段使用默认值
}

// Handle 已注册的设置组, 用于读取当前值
type Handle[T any] struct {
	g *group
}

// group 设置组定义, 由 Register 根据结构体 tag 生成
type group struct {
	key         string
	label       string
	description string
	category    string
	sort        int
	fields      []Field
	defaults    func() any // 返回指向默认值的指针
}

var (
	// Categories 全部分类, 按展示顺序
	Categories = []Category{
		{Key: CategorySystem, Label: "系统"},
		{Key: CategoryGame, Label: "游戏"},
	}

	// groups 已注册的设置组, 按分类和 Sort 排列
	groups     []*group
	keyPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

// Register 注册一个设置组, 在包级变量中调用, key 重复、分类未知或字段类型不支持时 panic
func Register[T any](def Group[T]) *Handle[T] {
	if !keyPattern.MatchString(def.Key) {
		panic(fmt.Sprintf("settings: invalid group key %q", def.Key))
	}
	if findGroup(def.Key) != nil {
		panic(fmt.Sprintf("settings: group %s already registered", def.Key))
	}
	if categoryIndex(def.Category) < 0 {
		panic(fmt.Sprintf("settings: group %s: unknown category %q", def.Key, def.Category))
	}
	g := newGroup(def)
	groups = append(groups, g)
	slices.SortStableFunc(groups, func(a, b *group) int {
		if c := categoryIndex(a.category) - categoryIndex(b.category); c != 0 {
			return c
		}
		return a.sort - b.sort
	})
	return &Handle[T]{g: g}
}

// Default 默认值, 每次返回新的副本
func (h *Handle[T]) Default() *T {
	return h.g.defaults().(*T)
}

// Key 设置组的 key
func (h *Handle[T]) Key() string {
	return h.g.key
}

// categoryIndex 分类的展示顺序, 未知分类返回 -1
func categoryIndex(category string) int {
	return slices.IndexFunc(Categories, func(c Category) bool { return c.Key == category })
}

// newGroup 根据结构体 tag 生成设置组定义
func newGroup[T any](def Group[T]) *group {
	g := &group{
		key:         def.Key,
		label:       def.Label,
		description: def.Description,
		category:    def.Category,
		sort:        def.Sort,
		defaults:    func() any { return def.Defaults() },
	}
	typ := reflect.TypeFor[T]()
	for i, described := range params.Describe(typ, def.Key, vocabulary) {
		sf := typ.Field(i)
		name := def.Key + "." + sf.Name
		f := Field{
			Field:  described,
			Source: sf.Tag.Get("source"),
			Secret: sf.Tag.Get("secret") == "true",
			Public: sf.Tag.Get("public") == "true",
			index:  i,
		}
		switch {
		case f.Secret && (f.Type != "string" || len(f.Options) > 0 || f.Source != ""):
			panic(fmt.Sprintf("settings: %s: only plain strings can be secret", name))
		case f.Source != "" && f.Type != "string" && f.Type != "string_list" && f.Type != "scope":
			panic(fmt.Sprintf("settings: %s: resource fields must be strings, string lists or scopes", name))
		case f.Source != "" && (len(f.Options) > 0 || sf.Tag.Get("input") != ""):
			panic(fmt.Sprintf("settings: %s: source cannot be combined with options or input", name))
		case f.Type == "scope":
			if reflect.ValueOf(g.defaults()).Elem().Field(i).Interface().(scopeField).Mode() == "" {
				panic(fmt.Sprintf("settings: %s: scope requires an explicit default", name))
			}
		case f.Secret:
			f.Input = "password"
		case f.Source != "" && f.Type == "string":
			f.Input = "select"
		}
		g.fields = append(g.fields, f)
	}
	return g
}

// findGroup 按 key 查找设置组, 不存在时返回 nil
func findGroup(key string) *group {
	for _, g := range groups {
		if g.key == key {
			return g
		}
	}
	return nil
}

// field 按字段名查找字段, 不存在时返回 nil
func (g *group) field(key string) *Field {
	for i := range g.fields {
		if g.fields[i].Key == key {
			return &g.fields[i]
		}
	}
	return nil
}

// view 只返回静态选项和动态来源名称。
func (g *group) view(row *Setting, value any, broken []string) GroupView {
	view := GroupView{
		Key:           g.key,
		Label:         g.label,
		Description:   g.description,
		Category:      g.category,
		Fields:        slices.Clone(g.fields),
		Value:         g.values(value, false),
		SecretsSet:    g.secretsSet(value),
		SecretsBroken: broken,
		UpdatedBy:     row.UpdatedBy,
	}
	if row.Key != "" {
		view.UpdatedAt = &row.UpdatedAt
	}
	return view
}

// merge 把提交的 JSON 合并到当前值上并校验
//
// 没有提交的字段保持当前值; 密钥字段提交空字符串表示不修改, 需要清空时放进 clearSecrets;
// broken 为当前值中无法解密的密钥字段, 这些字段必须重新填写或清空, 否则保存会把原密文覆盖为空。
func (g *group) merge(tx *gorm.DB, cur any, broken []string, raw json.RawMessage, clearSecrets []string) (any, error) {
	next := clone(cur)
	var submitted map[string]json.RawMessage
	if err := json.Unmarshal(raw, &submitted); err != nil || submitted == nil {
		return nil, fault.Invalid(ValueInvalid)
	}
	for key, data := range submitted {
		f := g.field(key)
		if f == nil || bytes.Equal(data, []byte("null")) {
			return nil, fault.Invalid(ValueInvalid)
		}
		// 单独解码提交的字段，数组必须完整替换，不能复用旧切片中的元素。
		dst := reflect.ValueOf(next).Elem().Field(f.index)
		dst.SetZero()
		if err := json.Unmarshal(data, dst.Addr().Interface()); err != nil {
			return nil, fault.Invalid(ValueInvalid)
		}
	}
	for _, key := range clearSecrets {
		if f := g.field(key); f == nil || !f.Secret {
			return nil, fault.Invalid(ValueInvalid)
		}
	}

	cv, nv := reflect.ValueOf(cur).Elem(), reflect.ValueOf(next).Elem()
	for _, f := range g.fields {
		fv := nv.Field(f.index)
		switch {
		case !f.Secret:
		case slices.Contains(clearSecrets, f.Key):
			fv.SetString("")
		case fv.String() != "":
		case slices.Contains(broken, f.Key):
			return nil, fault.Invalid(SecretBroken, f.Label)
		default:
			fv.SetString(cv.Field(f.index).String())
		}
	}

	if err := g.validate(tx, next); err != nil {
		return nil, err
	}
	return next, nil
}

// validate 按 binding 规则校验, 并检查下拉框和引用字段的值是否在可选值中; 引用字段可以为空, 表示没有选择, 必填的由 binding 规则限制
func (g *group) validate(tx *gorm.DB, v any) error {
	if err := params.ValidateStruct(v); err != nil {
		return err
	}
	rv := reflect.ValueOf(v).Elem()
	sources := make(map[string]map[string]bool)
	for _, f := range g.fields {
		if len(f.Options) == 0 && f.Source == "" {
			continue
		}
		field := rv.Field(f.index)
		if f.Type == "scope" {
			scope := field.Interface().(scopeField)
			if err := scope.Validate(&resource.Default, tx, f.Source); err != nil {
				return err
			}
			continue
		}
		var values []string
		if f.Input == "multiselect" {
			if f.Required && field.Len() == 0 {
				return fault.Invalid(OptionInvalid, f.Label)
			}
			for i := 0; i < field.Len(); i++ {
				values = append(values, fmt.Sprint(field.Index(i).Interface()))
			}
		} else if f.Source == "" || field.String() != "" {
			values = []string{field.String()}
		}
		if len(values) == 0 {
			continue
		}
		allowed := sources[f.Source]
		if allowed == nil {
			choices := f.Options
			if f.Source != "" {
				catalog, err := resource.Default.Load(tx, f.Source)
				if err != nil {
					return err
				}
				choices = catalog.Items
			}
			allowed = make(map[string]bool, len(choices))
			for _, o := range choices {
				allowed[string(o.Value)] = !o.Disabled
			}
			if f.Source != "" {
				sources[f.Source] = allowed
			}
		}
		seen := make(map[string]bool, len(values))
		for _, value := range values {
			if !allowed[value] || seen[value] {
				return fault.Invalid(OptionInvalid, f.Label)
			}
			seen[value] = true
		}
	}
	return nil
}

// diff 本次修改了哪些字段, 用于操作日志, 密钥字段不记录内容
//
// 无法解密的密钥字段经过 merge 后一定是重新填写或清空, 都算修改, 需要写库覆盖原密文。
func (g *group) diff(cur any, broken []string, next any) map[string]interface{} {
	changes := map[string]interface{}{}
	cv, nv := reflect.ValueOf(cur).Elem(), reflect.ValueOf(next).Elem()
	for _, f := range g.fields {
		oldValue, newValue := cv.Field(f.index).Interface(), nv.Field(f.index).Interface()
		if reflect.DeepEqual(oldValue, newValue) && !slices.Contains(broken, f.Key) {
			continue
		}
		if f.Secret {
			if newValue == "" {
				changes[f.Key] = "<cleared>"
			} else {
				changes[f.Key] = "<updated>"
			}
			continue
		}
		changes[f.Key] = map[string]interface{}{"old": oldValue, "new": newValue}
	}
	return changes
}

// encode 序列化为存库的 JSON, 密钥字段加密
func (g *group) encode(v any) (string, error) {
	stored := clone(v)
	rv := reflect.ValueOf(stored).Elem()
	for _, f := range g.fields {
		fv := rv.Field(f.index)
		if !f.Secret || fv.String() == "" {
			continue
		}
		ciphertext, err := encryptSecret(fv.String(), g.key+"."+f.Key)
		if err != nil {
			return "", err
		}
		fv.SetString(ciphertext)
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// decode 把库里的 JSON 解析到默认值之上并解密密钥字段, 返回设置值和无法解密的密钥字段
//
// 未保存过时为默认值; 库里没有的字段(新加的字段)保持默认值, 多余的字段(已删除的字段)忽略;
// 无法解密的密钥字段(如 app.secret_key 被修改)按空值使用, 但会阻止保存, 避免把原密文覆盖掉。
func (g *group) decode(ctx context.Context, row *Setting) (any, []string) {
	v := g.defaults()
	if row.Key == "" {
		return v, nil
	}
	// 已保存的设置若缺少授权或格式错误，不能继承可能放宽权限的默认值。
	rv := reflect.ValueOf(v).Elem()
	for _, f := range g.fields {
		if f.Type != "scope" {
			continue
		}
		switch scope := rv.Field(f.index).Addr().Interface().(type) {
		case *resource.Scope[resource.Code]:
			*scope = resource.DenyAll[resource.Code]()
		case *resource.Scope[resource.ID]:
			*scope = resource.DenyAll[resource.ID]()
		}
	}
	if err := json.Unmarshal([]byte(row.Value), v); err != nil {
		logger.ErrorF(ctx, "[Settings] decode %s failed: %v", g.key, err)
	}
	var broken []string
	for _, f := range g.fields {
		fv := rv.Field(f.index)
		if !f.Secret || fv.String() == "" {
			continue
		}
		plaintext, err := decryptSecret(fv.String(), g.key+"."+f.Key)
		if err != nil {
			logger.ErrorF(ctx, "[Settings] decrypt %s.%s failed: %v", g.key, f.Key, err)
			broken = append(broken, f.Key)
		}
		fv.SetString(plaintext)
	}
	return v, broken
}

// values 转为 字段名 -> 值, 密钥字段返回空字符串, 列表为空时返回空数组; onlyPublic 为 true 时只返回公开字段
func (g *group) values(v any, onlyPublic bool) map[string]interface{} {
	result := map[string]interface{}{}
	rv := reflect.ValueOf(v).Elem()
	for _, f := range g.fields {
		fv := rv.Field(f.index)
		switch {
		case onlyPublic && !f.Public:
		case f.Secret:
			result[f.Key] = ""
		case fv.Kind() == reflect.Slice && fv.IsNil():
			result[f.Key] = reflect.MakeSlice(fv.Type(), 0, 0).Interface()
		default:
			result[f.Key] = fv.Interface()
		}
	}
	return result
}

// secretsSet 各密钥字段是否已设置
func (g *group) secretsSet(v any) map[string]bool {
	result := map[string]bool{}
	rv := reflect.ValueOf(v).Elem()
	for _, f := range g.fields {
		if f.Secret {
			result[f.Key] = rv.Field(f.index).String() != ""
		}
	}
	return result
}

// clone 复制设置值, 切片字段也复制一份, 修改副本不会影响原值
func clone(v any) any {
	src := reflect.ValueOf(v).Elem()
	dst := reflect.New(src.Type())
	dst.Elem().Set(src)
	for i := range src.NumField() {
		if fv := src.Field(i); fv.Kind() == reflect.Slice && !fv.IsNil() {
			copied := reflect.MakeSlice(fv.Type(), fv.Len(), fv.Len())
			reflect.Copy(copied, fv)
			dst.Elem().Field(i).Set(copied)
		}
	}
	return dst.Interface()
}
