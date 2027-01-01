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

// SourceCurrency 可选值来源: 全部启用的货币, 值为货币代码; 参数字段用 input:"currency" 引用, 设置组用 source:"currency"
const SourceCurrency = "currency"

// 业务类型, 本模块自身产生的流水类型; 其他模块在各自的 constants.go 中定义并在 init 中登记
const (
	BizAdminAdjust = "admin_adjust" // 管理员调账
)

// 推送给客户端的消息类型
const (
	MessageBalanceChanged = "wallet:balance_changed" // 余额变动, data 为 BalanceChangedMessage
)

// MaxAmount 单笔变动金额上限, 防止异常请求一次写入过大金额
const MaxAmount int64 = 1_000_000_000_000

// 操作日志的对象类型, 见 audit.Record
const (
	TargetCurrency = "currency" // target_id 固定为 0, 货币代码见 detail.code
)

// 操作日志的操作类型, 格式为 "模块.动作", 在 init 中登记
const (
	ActionWalletAdjust   = "admin.wallet_adjust"
	ActionCurrencyCreate = "admin.currency_create"
	ActionCurrencyUpdate = "admin.currency_update"
)
