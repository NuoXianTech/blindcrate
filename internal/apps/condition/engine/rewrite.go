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
	"maps"
)

// Rewrite 仅改写注册字段中声明的字符串引用，保持子项顺序和精确数值。
// 未知的事实保留原样，保存前由编译器拒绝。
func (r *Registry) Rewrite(expr Expression, fn func(input, value string) string) Expression {
	if expr.node == nil {
		return expr
	}
	var walk func(*node) *node
	walk = func(n *node) *node {
		next := *n
		if n.Op != "" {
			next.Children = make([]*node, len(n.Children))
			for i, c := range n.Children {
				next.Children[i] = walk(c)
			}
		} else if d := r.defs[n.Fact]; d != nil {
			next.Params = maps.Clone(n.Params)
			for _, field := range d.meta.Fields {
				if value, ok := stringValue(n.Params[field.Key]); ok {
					next.Params[field.Key], _ = json.Marshal(fn(field.Input, value))
				}
			}
		}
		return &next
	}
	return Expression{node: walk(expr.node)}
}
