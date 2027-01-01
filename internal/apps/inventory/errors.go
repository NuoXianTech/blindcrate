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

const (
	SaleDenied           = "未授权出售藏品"
	QuantityInvalid      = "数量不合法"
	InsufficientQuantity = "物品数量不足"
	IdempotencyConflict  = "幂等键已被其他请求使用"
	DuplicateRequest     = "请求正在处理, 请勿重复提交"
	ItemNotSellable      = "物品不可出售"
	SellItemDuplicated   = "同一物品只能提交一次"
	SellPriceChanged     = "物品售价已变动, 请刷新后重试"
	SellFeeRateChanged   = "出售手续费率已变动, 请确认新的手续费后重试"
	SellAmountExceeded   = "单次出售金额过大, 请分批出售"
	CollectibleReserved  = "收藏保护已开启, 每种藏品至少保留 1 件, 请重新确认出售数量"
)
