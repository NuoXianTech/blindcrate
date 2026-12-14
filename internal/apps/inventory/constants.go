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

package inventory

// 业务类型, 本模块自身产生的流水类型; 其他模块在各自的 constants.go 中定义并在 init 中登记
const (
	BizAdminAdjust = "admin_adjust"  // 管理员发放或扣除
	BizItemSell    = "item_sell"     // 出售物品与对应入账, biz_id 为出售单 ID
	BizItemSellFee = "item_sell_fee" // 出售物品的手续费, 入账后扣除, biz_id 为出售单 ID
)

// 推送给客户端的消息类型
const (
	MessageItemsChanged = "inventory:items_changed" // 背包物品数量变动, data 为 ItemsChangedMessage
)

// MaxQuantity 单笔变动数量上限, 防止异常请求一次写入过多物品
const MaxQuantity int64 = 1_000_000

// 操作日志的操作类型, 格式为 "模块.动作", 在 init 中登记
const (
	ActionInventoryAdjust = "admin.inventory_adjust"
)
