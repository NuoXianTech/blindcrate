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
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

// CreateIdempotent 在事务内按 idempotency_key 幂等插入一条记录
//
// 当 idempotency_key 已存在(含软删除记录)时, 回读已有记录写入 target 并比对 fields 快照:
// 内容一致时返回 replayed=true; 内容不一致时返回 fault.Conflict(conflictMsg)。
func CreateIdempotent[T any](
	tx *gorm.DB,
	target *T,
	key string,
	conflictMsg string,
	fields func(*T) map[string]any,
) (replayed bool, err error) {
	result := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "idempotency_key"}},
		DoNothing: true,
	}).Create(target)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return false, nil
	}
	requested := fields(target)
	var existing T
	if err := tx.Unscoped().Where("idempotency_key = ?", key).First(&existing).Error; err != nil {
		return false, err
	}
	*target = existing
	if len(audit.Changes(fields(target), requested)) > 0 {
		return false, fault.Conflict(conflictMsg)
	}
	return true, nil
}

// TruncateMinute 去掉时间中的秒与纳秒, 为空时返回 nil
func TruncateMinute(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	truncated := t.Truncate(time.Minute)
	return &truncated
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
