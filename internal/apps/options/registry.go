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

package options

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/cache"

	"gorm.io/gorm"
)

// Choice 是动态表单共用的展示格式。数字 ID 在离开资源来源后转成十进制文本。
type Choice = Option[Code]

type Source[K Key] struct {
	KeyColumn string // 授权校验时按该列筛选，非数据库来源可留空。
	Namespace string // 非空时，查询快照随业务配置一起失效。
	List      func(*gorm.DB) ([]Option[K], error)
	Default   K
	First     bool
	Free      bool
}

type Catalog struct {
	Items   []Choice
	Default string
	Free    bool
}

type Registry struct {
	sources map[string]entry
}

// Default 只在模块初始化时登记，运行期间只读。
var Default Registry

type entry struct {
	keyColumn string
	keyType   reflect.Type
	load      func(*gorm.DB) (Catalog, error)
	snapshot  *cache.Store[*index]
	valid     func(Code) bool
}

var namePattern = regexp.MustCompile("^[a-z][a-z0-9_]*$")

func Register[K Key](r *Registry, name string, source Source[K]) {
	_, exists := r.sources[name]
	if !namePattern.MatchString(name) || source.List == nil || exists {
		panic(fmt.Sprintf("options: invalid or duplicate source %q", name))
	}
	if source.KeyColumn != "" && !namePattern.MatchString(source.KeyColumn) {
		panic(fmt.Sprintf("options: invalid key column for %s", name))
	}
	var zero K
	if source.Default != zero && (source.First || !source.Default.valid()) {
		panic(fmt.Sprintf("options: invalid default for %s", name))
	}
	if r.sources == nil {
		r.sources = make(map[string]entry)
	}
	load := func(tx *gorm.DB) (Catalog, error) {
		rows, err := source.List(tx)
		if err != nil {
			return Catalog{}, fmt.Errorf("options: load %s: %w", name, err)
		}
		out := Catalog{Items: make([]Choice, len(rows)), Free: source.Free}
		if source.Default != zero {
			out.Default = source.Default.text()
		}
		seen := make(map[K]bool, len(rows))
		for i, row := range rows {
			if !row.Value.valid() || seen[row.Value] || strings.TrimSpace(row.Label) == "" {
				return Catalog{}, fmt.Errorf("options: invalid or duplicate option in %s at %d", name, i)
			}
			seen[row.Value] = true
			value := row.Value.text()
			out.Items[i] = Choice{Value: Code(value), Label: row.Label, Hint: row.Hint, Image: row.Image, Disabled: row.Disabled, Quality: row.Quality}
			if source.First && out.Default == "" && !row.Disabled {
				out.Default = value
			}
		}
		return out, nil
	}
	e := entry{keyColumn: source.KeyColumn, load: load, valid: zero.validText, keyType: reflect.TypeFor[K]()}
	if source.Namespace != "" {
		e.snapshot = cache.New[*index](source.Namespace, cache.DefaultConfigTTL)
	}
	r.sources[name] = e
}

func (c Code) text() string { return string(c) }
func (id ID) text() string  { return strconv.FormatUint(uint64(id), 10) }

func (r *Registry) Load(tx *gorm.DB, name string) (Catalog, error) {
	e, ok := r.sources[name]
	if !ok {
		return Catalog{}, fmt.Errorf("options: unknown source %q", name)
	}
	return e.load(tx)
}

// MaxScopeValues 限制单次配置的数量，两层权限交集的排除列表可以更长。
const MaxScopeValues = 256

// Validate 检查保存时的资源来源和可选性。直接在当前事务读取，避免使用过期的查询缓存。
func (s Scope[K]) Validate(r *Registry, tx *gorm.DB, source string) error {
	e, ok := r.sources[source]
	if !ok || e.keyType != reflect.TypeFor[K]() {
		return fmt.Errorf("options: invalid scope source %q for %T", source, s)
	}
	if s.mode == "" {
		return fault.Invalid("请选择授权范围")
	}
	if len(s.values) > MaxScopeValues {
		return fault.Invalid("授权范围最多可选择 %d 项", MaxScopeValues)
	}
	if len(s.values) == 0 {
		return nil
	}
	if e.keyColumn != "" {
		tx = tx.Where(e.keyColumn+" IN ?", s.values)
	}
	catalog, err := e.load(tx)
	if err != nil {
		return err
	}
	enabled := make(map[string]bool, len(catalog.Items))
	for _, item := range catalog.Items {
		enabled[string(item.Value)] = !item.Disabled
	}
	for _, v := range s.values {
		if !enabled[v.text()] {
			return fault.Invalid("授权范围包含不存在或已停用的资源")
		}
	}
	return nil
}
