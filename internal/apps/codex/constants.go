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

// Package codex 图鉴: 玩家收集过的藏品, 以及集齐后可以领取奖励的收集组
//
//   - 收集: 直接读取背包的 inventory_items, 第一次获得一种物品时插入一行, 数量扣到 0 也保留, 不另外记录;
//     物品改为藏品后, 以前获得过它的玩家也算已收集
//   - 范围: 只算启用的藏品; 下架的藏品和道具不进图鉴, 收集组中这些物品也不计入进度,
//     下架期间集齐其余藏品的玩家即可领取, 重新上架后已领取的不受影响
//   - 展示: 没有收集的藏品只返回品质和图片, 名称、说明和售价收集后才返回; 售价随物品的当前价格变动
//   - 领取: 集齐收集组中全部启用的藏品后领取, 每个收集组只能领取一次, 见 Claim 和 ClaimAll
//   - 条件: 注册按图鉴进度检查的条件类型, 地图、商品和任务可以要求收集过某件物品、集齐某个收集组或收集够多少种, 见 conditions.go
package codex

// BizReward 领取收集组奖励的流水业务类型, biz_id 为收集组 ID
const BizReward = "codex_reward"

// 条件类型
const (
	TypeCollected      = "codex_item"  // 收集过指定的物品
	TypeSetCompleted   = "codex_set"   // 集齐指定的收集组
	TypeCollectedCount = "codex_count" // 图鉴中已收集的藏品不少于指定的种数
)

// SourceSet 可选值来源: 全部收集组, 值为收集组代码
const SourceSet = "codex_set"

// 操作日志
const (
	TargetSet = "codex_set" // target_id 为收集组 ID

	ActionCreate = "admin.codex_set_create"
	ActionUpdate = "admin.codex_set_update"
	ActionDelete = "admin.codex_set_delete"
)

// 收集组的限制
const (
	maxNameLength        = 64
	maxDescriptionLength = 255
	MaxSetItems          = 200               // 一个收集组最多的物品数
	claimAllSavePoint    = "codex_claim_all" // 一键领取单个收集组失败时回滚用的保存点名
)
