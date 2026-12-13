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
	"fmt"

	"gorm.io/gorm"
)

// isValidSavePointName 校验保存点名称是否为合法 SQL 标识符, 防止拼接出非法语句
func isValidSavePointName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

// ReleaseSavePoint 释放事务 tx 中的保存点 name, 避免单事务内累积大量子事务触发 SubtransSLRU 争用
func ReleaseSavePoint(tx *gorm.DB, name string) error {
	if !isValidSavePointName(name) {
		return fmt.Errorf("db: invalid savepoint name %q", name)
	}
	return tx.Exec("RELEASE SAVEPOINT " + name).Error
}

// WithSavePoint 在事务 tx 的保存点 name 内执行 fn, 并在成功和回滚两条路径上都及时释放保存点
//
// PostgreSQL 执行 ROLLBACK TO SAVEPOINT 后保存点仍处于活跃状态, 因此回滚后同样必须 RELEASE,
// 以保证批量循环中事务内活跃子事务数始终为 0。
// 直接执行原生 SAVEPOINT / ROLLBACK TO SAVEPOINT / RELEASE SAVEPOINT 语句并检查其错误, 避免 gorm postgres 驱动的 SavePoint/RollbackTo 吞掉 Exec 错误。
// 若 fn 返回错误且回滚与释放成功, 原样返回 fn 的错误; 若创建、回滚或释放保存点本身失败, 直接返回该数据库错误。
func WithSavePoint(tx *gorm.DB, name string, fn func() error) error {
	if !isValidSavePointName(name) {
		return fmt.Errorf("db: invalid savepoint name %q", name)
	}
	if err := tx.Exec("SAVEPOINT " + name).Error; err != nil {
		return err
	}
	if fnErr := fn(); fnErr != nil {
		if rbErr := tx.Exec("ROLLBACK TO SAVEPOINT " + name).Error; rbErr != nil {
			return rbErr
		}
		if relErr := ReleaseSavePoint(tx, name); relErr != nil {
			return relErr
		}
		return fnErr
	}
	return ReleaseSavePoint(tx, name)
}
