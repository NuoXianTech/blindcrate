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
	"regexp"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

var scopeNamers = map[string]ScopeNamer{}

// ScopeNamer 返回统计范围的展示名称, 如 "排位"、"码头仓库"
type ScopeNamer func(tx *gorm.DB, scope string) (string, error)

// RegisterScopeNamer 为一类统计范围注册展示名称, 需要在启动前调用
//
// prefix 为统计范围中第一个冒号之前的部分, 如 mode、venue; 没有注册的类别直接展示统计范围本身。
func RegisterScopeNamer(prefix string, namer ScopeNamer) {
	if _, ok := scopeNamers[prefix]; ok {
		panic(fmt.Sprintf("condition: scope namer %s already registered", prefix))
	}
	scopeNamers[prefix] = namer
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

// sqlIdentPattern 登记条件列货币引用时的表名和列名格式校验
var sqlIdentPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

const currencyPath = `$.**.params.currency ? (@ == $code)`

// RegisterCurrencyUsage 登记一个保存条件的 JSONB 列(含软删除行), 用于防止货币被条件引用后修改小数位; 需要在启动前调用
func RegisterCurrencyUsage(table, column string) {
	if !sqlIdentPattern.MatchString(table) || !sqlIdentPattern.MatchString(column) {
		panic(fmt.Sprintf("condition: invalid table or column name %q.%q", table, column))
	}
	query := currencyUsageSQL(table, column)
	wallet.RegisterCurrencyUsage(table+"."+column, func(tx *gorm.DB, code string) (bool, error) {
		var used bool
		err := tx.Raw(query, currencyPath, code).Scan(&used).Error
		return used, err
	})
}

// currencyUsageSQL 构造 JSONB 条件列(含嵌套条件组)是否包含指定货币条件的 EXISTS 查询
func currencyUsageSQL(table, column string) string {
	return fmt.Sprintf(
		`SELECT EXISTS (SELECT 1 FROM %s WHERE jsonb_path_exists(%s, ?::jsonpath, jsonb_build_object('code', ?::text)))`,
		table, column,
	)
}
