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

package match

import (
	"context"

	"github.com/NuoXianTech/blindcrate/internal/logger"
	"gorm.io/gorm"
)

// commitHooksKey 对局事务的 context 中提交后回调的 key
type commitHooksKey struct{}

// commitHooks 对局事务提交后要执行的回调
type commitHooks struct {
	fns []func(ctx context.Context)
}

// withCommitHooks 返回带有回调列表的 context, 在它上面开启的事务中可以调用 AfterCommit
func withCommitHooks(ctx context.Context) (context.Context, *commitHooks) {
	hooks := &commitHooks{}
	return context.WithValue(ctx, commitHooksKey{}, hooks), hooks
}

func (h *commitHooks) len() int { return len(h.fns) }

// truncate 撤销保存点回滚前登记的回调
func (h *commitHooks) truncate(n int) { h.fns = h.fns[:n] }

// run 按登记顺序执行回调, 需要在事务提交后调用
func (h *commitHooks) run(ctx context.Context) {
	for _, fn := range h.fns {
		fn(ctx)
	}
}

// AfterCommit 登记对局事务提交后执行的回调, 如 reward.Result.Push 和玩法自己的推送; 事务回滚时不执行
//
// 只能在 Mode 的钩子和 AdvanceFunc 中调用, 回调在推送 MessageUpdated 之后按登记顺序执行;
// Admit 拒绝玩家时, 该玩家准入时登记的回调一起撤销。在其他事务中调用时回调被丢弃并记录日志。
func AfterCommit(tx *gorm.DB, fn func(ctx context.Context)) {
	ctx := tx.Statement.Context
	hooks, ok := ctx.Value(commitHooksKey{}).(*commitHooks)
	if !ok {
		logger.ErrorF(ctx, "[Match] AfterCommit called outside a match transaction")
		return
	}
	hooks.fns = append(hooks.fns, fn)
}
