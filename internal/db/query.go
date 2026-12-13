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

package db

import (
	"context"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// likeEscaper 转义 LIKE 通配符, 用户名里常见的下划线也是通配符
var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// EscapeLike 转义 LIKE 通配符, 用于前缀或包含搜索
func EscapeLike(s string) string {
	return likeEscaper.Replace(s)
}

// WhereKeyword 在多列上按不区分大小写的包含条件过滤, keyword 为空时原样返回
func WhereKeyword(query *gorm.DB, keyword string, cols ...string) *gorm.DB {
	if keyword == "" || len(cols) == 0 {
		return query
	}
	pattern := "%" + EscapeLike(keyword) + "%"
	conds := make([]string, len(cols))
	args := make([]any, len(cols))
	for i, col := range cols {
		conds[i] = col + " ILIKE ?"
		args[i] = pattern
	}
	return query.Where(strings.Join(conds, " OR "), args...)
}

// Paginate 执行 Count + Order + Offset + Limit + Find 分页查询
func Paginate[T any](query *gorm.DB, current, size int, order string) (int64, []T, error) {
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}
	items := []T{}
	q := query
	if order != "" {
		q = q.Order(order)
	}
	if err := q.Offset((current - 1) * size).Limit(size).Find(&items).Error; err != nil {
		return 0, nil, err
	}
	return total, items, nil
}

// LockBy 在事务中按指定列加行锁查询单条记录
func LockBy[T any](tx *gorm.DB, target *T, col string, val any) error {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(col+" = ?", val).First(target).Error
}

// LockByID 在事务中按主键 id 加行锁查询单条记录
func LockByID[T any](tx *gorm.DB, target *T, id uint64) error {
	return LockBy(tx, target, "id", id)
}

// TxContext 提取 GORM 句柄关联的上下文, 缺失时回退为 context.Background()
func TxContext(tx *gorm.DB) context.Context {
	if tx != nil && tx.Statement != nil && tx.Statement.Context != nil {
		return tx.Statement.Context
	}
	return context.Background()
}
