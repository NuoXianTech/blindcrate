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
	"errors"
	"time"

	"gorm.io/gorm"
)

// lockPrefix 咨询锁的 key 的前缀, 与同一个数据库中的其他应用区分
const lockPrefix = "blindcrate:"

// unlockTimeout 释放会话级咨询锁的超时上限
const unlockTimeout = 5 * time.Second

// Lock 在事务 tx 中取得名为 name 的排他咨询锁, 事务结束时自动释放; 同名的并发事务在这里排队
//
// name 用模块加业务键, 如 "shop:12"(同一用户的购买)、"wallet:<幂等键>"。锁按 name 的 64 位哈希取,
// tx 必须是调用方开启的事务。
func Lock(tx *gorm.DB, name string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", lockPrefix+name).Error
}

// LockShared 在事务 tx 中取得名为 name 的共享咨询锁, 事务结束时自动释放
//
// 并发调用 LockShared 互不阻塞, 且不修改表行头、不产生 PostgreSQL MultiXact 争用; 仅与同名 Lock 互斥。
// tx 必须是调用方开启的事务。
func LockShared(tx *gorm.DB, name string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(hashtextextended(?, 0))", lockPrefix+name).Error
}

// WithTryLock 在独立数据库连接上尝试取得名为 name 的会话级排他咨询锁, 取得后执行 fn 并在返回时释放
//
// 适用于包含多个短事务的定时任务(如分批结算赛季), 既避免长事务持锁又防止多 worker 并发执行同一任务;
// 即使 fn panic 也会在连接归还连接池前释放锁, 连接异常断开时 PostgreSQL 自动释放该锁。
// 已被其他会话持有时直接返回 acquired=false, 不执行 fn。
func WithTryLock(ctx context.Context, name string, fn func(context.Context) error) (acquired bool, err error) {
	sqlDB, err := DB(ctx).DB()
	if err != nil {
		return false, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()

	key := lockPrefix + name
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key).Scan(&acquired); err != nil {
		return false, err
	}
	if !acquired {
		return false, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		if _, unlockErr := conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock(hashtextextended($1, 0))", key); unlockErr != nil {
			err = errors.Join(err, unlockErr)
		}
	}()

	return true, fn(ctx)
}
