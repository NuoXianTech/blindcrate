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

package wallet

import (
	"fmt"
	"regexp"
	"slices"

	"gorm.io/gorm"
)

// CurrencyUsageCheck 检查某种货币是否已被业务引用, tx 为调用方开启的事务
type CurrencyUsageCheck func(tx *gorm.DB, code string) (bool, error)

// currencyUsageEntry 一项已登记的货币引用检查
type currencyUsageEntry struct {
	name  string
	check CurrencyUsageCheck
}

var (
	// sqlIdentPattern 登记表名和列名时的格式校验, 拼进 SQL 前确保安全
	sqlIdentPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

	// currencyUsages 已登记的货币引用检查, 按登记顺序, 只在启动前写入
	currencyUsages []currencyUsageEntry
)

// RegisterCurrencyColumn 登记一个直接保存货币代码的表列(含软删除行), 需要在启动前调用; 表名、列名非法或重复时 panic
func RegisterCurrencyColumn(table, column string) {
	checkSQLIdent(table)
	checkSQLIdent(column)
	query := fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE %s = ?)", table, column)
	RegisterCurrencyUsage(table+"."+column, func(tx *gorm.DB, code string) (bool, error) {
		var used bool
		err := tx.Raw(query, code).Scan(&used).Error
		return used, err
	})
}

// RegisterCurrencyUsage 登记一项自定义的货币引用检查(如 JSONB 配置或系统设置), 需要在启动前调用; 名称非法或重复时 panic
func RegisterCurrencyUsage(name string, check CurrencyUsageCheck) {
	if name == "" || check == nil {
		panic(fmt.Sprintf("wallet: invalid currency usage check %q", name))
	}
	if slices.ContainsFunc(currencyUsages, func(e currencyUsageEntry) bool { return e.name == name }) {
		panic(fmt.Sprintf("wallet: currency usage check %s already registered", name))
	}
	currencyUsages = append(currencyUsages, currencyUsageEntry{name: name, check: check})
}

// IsCurrencyUsed 检查货币是否已被余额表或任一已登记的业务引用; 命中一项即短路返回
//
// 对局、出售单和流水都会先写余额, wallet_balances 始终在最前检查。
func IsCurrencyUsed(tx *gorm.DB, code string) (bool, error) {
	var used bool
	if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM wallet_balances WHERE currency = ?)", code).Scan(&used).Error; err != nil {
		return false, err
	}
	if used {
		return true, nil
	}
	return isCurrencyUsedBy(tx, code, currencyUsages)
}

// isCurrencyUsedBy 按顺序执行指定的引用检查列表, 命中一项即短路返回
func isCurrencyUsedBy(tx *gorm.DB, code string, entries []currencyUsageEntry) (bool, error) {
	for _, entry := range entries {
		used, err := entry.check(tx, code)
		if err != nil || used {
			return used, err
		}
	}
	return false, nil
}

// checkSQLIdent 校验表名或列名, 不符合时 panic
func checkSQLIdent(name string) {
	if !sqlIdentPattern.MatchString(name) {
		panic(fmt.Sprintf("wallet: invalid table or column name %q", name))
	}
}
