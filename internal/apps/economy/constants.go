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

// Package economy 货币的产出和回收, 金额和费率见设置组 economy
//
// 产出: 新用户注册时以欢迎邮件发放新手资金; 回收: 出售物品时扣除手续费, 在 inventory 中按设置扣除。
package economy

// 新手欢迎邮件
const (
	// SourceWelcome 邮件来源: 新用户注册的新手资金, 来源单号为用户 ID
	SourceWelcome = "welcome"

	// BizSignupGrant 流水业务类型: 新用户注册时发放的新手资金, biz_id 为邮件 ID(历史直发流水为 user_id)
	BizSignupGrant = "signup_grant"

	// welcomeMailTitle 新手欢迎邮件的标题
	welcomeMailTitle = "欢迎加入"

	// welcomeMailContent 新手欢迎邮件的正文
	welcomeMailContent = "欢迎来到 BlindCrate! 附件是为你准备的新手启动资金, 请点击领取。"
)
