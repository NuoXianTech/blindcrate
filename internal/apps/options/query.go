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
	"context"
	"strings"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// Query 在分页检索与按值回显之间二选一。游标是上一页最后一个可见值。
type Query struct {
	Search string `json:"search,omitempty" maxlength:"128"`
	Cursor Code   `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty" minimum:"1" maximum:"100"`
	Values []Code `json:"values,omitempty" maxItems:"256"`
}

type index struct {
	items    []Choice
	position map[Code]int
	search   []string
}

func (e entry) lookup(tx *gorm.DB) (*index, error) {
	build := func(conn *gorm.DB) (*index, error) {
		c, err := e.load(conn)
		if err != nil {
			return nil, err
		}
		idx := &index{items: c.Items, position: make(map[Code]int, len(c.Items)), search: make([]string, len(c.Items))}
		for i, item := range c.Items {
			idx.position[item.Value] = i
			idx.search[i] = strings.ToLower(string(item.Value) + "\n" + item.Label + "\n" + item.Hint)
		}
		return idx, nil
	}
	if e.snapshot == nil {
		return build(tx)
	}
	return e.snapshot.Get(db.TxContext(tx), func(ctx context.Context) (*index, error) {
		return build(cache.LoaderDB(tx, ctx))
	})
}

func (q Query) valid(e entry) bool {
	if q.Values == nil {
		return q.Limit >= 0 && q.Limit <= 100 && utf8.RuneCountInString(q.Search) <= 128 && (q.Cursor == "" || e.valid(q.Cursor))
	}
	if len(q.Values) == 0 || len(q.Values) > 256 || q.Search != "" || q.Cursor != "" || q.Limit != 0 {
		return false
	}
	seen := make(map[Code]bool, len(q.Values))
	for _, v := range q.Values {
		if !e.valid(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

// Query 只缓存来源数据。权限过滤在每次查询时执行，回显与搜索均不可绕过。
func (r *Registry) Query(tx *gorm.DB, name string, q Query, visible func(Choice) bool) (Page[Code], error) {
	var page Page[Code]
	e, ok := r.sources[name]
	if !ok {
		return page, fault.NotFound("资源来源不存在")
	}
	if !q.valid(e) {
		return page, fault.Invalid("无效的资源查询参数")
	}
	idx, err := e.lookup(tx)
	if err != nil {
		return page, err
	}
	if q.Values != nil {
		page.Items = make([]Choice, 0, min(len(q.Values), len(idx.items)))
		for _, v := range q.Values {
			if i, found := idx.position[v]; found && visible(idx.items[i]) {
				page.Items = append(page.Items, idx.items[i])
			}
		}
		return page, nil
	}
	const defaultPageSize = 30
	if q.Limit == 0 {
		q.Limit = defaultPageSize
	}
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	matches := func(i int) bool { return strings.Contains(idx.search[i], needle) && visible(idx.items[i]) }
	start := 0
	if q.Cursor != "" {
		i, found := idx.position[q.Cursor]
		if !found || !matches(i) {
			return page, fault.Invalid("资源游标已失效，请重新查询")
		}
		start = i + 1
	}
	// 仅在无关键词且剩余候选充足时预留一页，容量固定，不由请求指定。
	page.Items = []Choice{}
	if needle == "" && q.Limit >= defaultPageSize && len(idx.items)-start >= defaultPageSize {
		page.Items = make([]Choice, 0, defaultPageSize)
	}
	for i := start; i < len(idx.items); i++ {
		if !matches(i) {
			continue
		}
		if len(page.Items) == q.Limit {
			page.NextCursor = string(page.Items[q.Limit-1].Value)
			break
		}
		page.Items = append(page.Items, idx.items[i])
	}
	return page, nil
}
