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

package params

import (
	"fmt"

	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"

	"gorm.io/gorm"
)

// inputs 不需要来源的输入方式
var inputs = map[string]bool{
	"text": true, "textarea": true, "datetime": true, "password": true, "select": true,
	"multiselect": true, "switch": true, "number": true, "list": true,
}

// Resolve 把表单描述中引用可选值来源的字段换成通用的下拉框(select)或带建议的输入框(suggest), 并填入当前的可选值和默认值
//
// 直接修改 fields, 需要传入 Schema.Fields 返回的副本; 来源没有登记时返回错误。没有引用来源的字段不查库, tx 可以为 nil。
func Resolve(tx *gorm.DB, fields []Field) error {
	for i := range fields {
		f := &fields[i]
		if inputs[f.Input] || f.Input == f.Type {
			continue
		}
		catalog, err := resource.Default.Load(tx, f.Input)
		if err != nil {
			return fmt.Errorf("params: field %s: %w", f.Key, err)
		}
		f.Options = catalog.Items
		f.Default = catalog.Default
		if catalog.Free {
			f.Input = "suggest"
		} else {
			f.Input = "select"
		}
	}
	return nil
}

// Form 表单描述, 引用可选值来源的字段已填入当前的可选值, 见 Resolve
func (s *Schema) Form(tx *gorm.DB) ([]Field, error) {
	fields := s.Fields()
	if err := Resolve(tx, fields); err != nil {
		return nil, err
	}
	return fields, nil
}
