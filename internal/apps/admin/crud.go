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

package admin

import (
	"context"
	"errors"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// LockByID 在事务中按 id 加行锁查询, 不存在时返回 fault.NotFound
func LockByID[T any](tx *gorm.DB, target *T, id uint64, notFoundMsg string) error {
	if err := db.LockByID(tx, target, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fault.NotFound(notFoundMsg)
		}
		return err
	}
	return nil
}

// Create 插入一条记录, 命中唯一约束时返回 fault.Conflict(uniqueMsg)
func Create[T any](ctx context.Context, target *T, uniqueMsg string) error {
	if err := db.DB(ctx).Create(target).Error; err != nil {
		if uniqueMsg != "" && db.IsUniqueViolation(err) {
			return fault.Conflict(uniqueMsg)
		}
		return err
	}
	return nil
}

// Update 在事务中加锁读取、应用修改、计算审计变更并保存; 无变更时不写库
func Update[T any](
	ctx context.Context,
	id uint64,
	notFoundMsg, uniqueMsg string,
	apply func(tx *gorm.DB, target *T) error,
	fields func(*T) map[string]any,
) (*T, map[string]any, error) {
	var (
		target  T
		changes map[string]any
	)
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := LockByID(tx, &target, id, notFoundMsg); err != nil {
			return err
		}
		old := target
		if err := apply(tx, &target); err != nil {
			return err
		}
		changes = audit.Changes(fields(&old), fields(&target))
		if len(changes) == 0 {
			return nil
		}
		return tx.Save(&target).Error
	})
	if err != nil {
		if uniqueMsg != "" && db.IsUniqueViolation(err) {
			return nil, nil, fault.Conflict(uniqueMsg)
		}
		return nil, nil, err
	}
	return &target, changes, nil
}

// Delete 在事务中加锁读取、执行可选前置钩子并删除记录
func Delete[T any](
	ctx context.Context,
	id uint64,
	notFoundMsg string,
	beforeDelete func(tx *gorm.DB, target *T) error,
) (*T, error) {
	var target T
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := LockByID(tx, &target, id, notFoundMsg); err != nil {
			return err
		}
		if beforeDelete != nil {
			if err := beforeDelete(tx, &target); err != nil {
				return err
			}
		}
		return tx.Delete(&target).Error
	})
	if err != nil {
		return nil, err
	}
	return &target, nil
}
