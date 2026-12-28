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

// Package match 多人对战的骨架: 对局、阶段推进、阶段超时、匹配和人机补位, 具体玩法通过 Mode 接入
//
// 新增一种玩法:
//   - 实现 Mode, 在玩法包的 init 中调用 Register, API 和 worker 进程都需要导入该包; 同一种玩法的不同场次注册为不同的代码
//   - 场次存在数据库中(如每张地图一种玩法)时, 改为调用 RegisterProvider 按代码前缀提供玩法, 后台增删场次不需要重启
//   - 排队凑满 MaxHumans 个真人时立即开局, 不够 PlayerCount 的座位由人机补齐; 只要求 MinHumans 个真人的玩法, 等满 BotFillAfter 后由人机补齐
//   - 人机的昵称从 bot 模块的昵称库中随机选取; 人机怎么行动由玩法决定, 一般在 Start 中用 bot.Assign 选出风格, 每轮用 bot.Decide 决策
//   - 防串通: 同一 IP(可以在排位设置中关闭)、同一设备的账号不排进同一局; 最近几局一起打过的人优先不排到一起, 等满 BotFillAfter 后放宽
//   - 对局由匹配创建, 先为每个真人调用 Mode.Admit 检查门槛和扣入场费, 再调用 Mode.Start 进入第一个阶段; 阶段到期时 worker 调用 Mode.OnTimeout
//   - 玩家操作(如出价)在玩法自己的 ws 处理函数中通过 AdvanceForPlayer 写入, 需要提前结束阶段时返回下一个阶段
//   - 玩法自己的数据(出价、手牌等)放在玩法自己的表中, 按 match_id 关联; 入场费和奖励在钩子中调用 reward.Apply
//
// 阶段切换后推送 MessageUpdated 给对局中的真人玩家; 玩家看到的对局不区分真人和人机。
// 玩法可以在玩家结算后释放对局(Phase.Release), 之后的阶段只用于展示, 玩家可以离开并加入新的队列。
// 客户端断线重连后调用 GET /matches/current 恢复当前对局。
package match

import "time"

// 对局状态
const (
	StatusPlaying   = "playing"   // 进行中
	StatusFinished  = "finished"  // 正常结束
	StatusCancelled = "cancelled" // 被管理员取消
)

// TypeNoActiveMatch 条件类型: 现在没有进行中的对局, 已经可以离开的对局不算
const TypeNoActiveMatch = "no_active_match"

// 取消对局通知邮件
const (
	// SourceMatchCancel 邮件来源: 管理员取消对局通知, 来源单号为对局公开编号
	SourceMatchCancel = "match_cancel"
	// cancelMailTitle 取消对局通知邮件的标题
	cancelMailTitle = "对局已取消"
)

// 推送给客户端的消息类型
const (
	MessageUpdated             = "match:updated"              // 对局开始、切换阶段或结束, data 为 MatchView
	MessageMatchmakingFailed   = "match:matchmaking_failed"   // 创建对局失败, 已移出队列, data 为 MatchmakingFailedMessage
	MessageMatchmakingRejected = "match:matchmaking_rejected" // 开局时不满足玩法的条件, 已移出队列, data 为 MatchmakingRejectedMessage
	MessageQueueUpdated        = "match:queue_updated"        // 队列中的人数变化, 推送给仍在队列中的人, data 为 QueueUpdatedMessage
)

const (
	// maxPlayers 每局最多的玩家数
	maxPlayers = 16
	// popScanLimit 单次组局 Lua 脚本最多扫描的队首候选人数, 防止高并发堆积时在单线程 Redis 内全表扫描
	popScanLimit = 128
	// timeoutGrace 阶段到期超过这个时间仍在进行中时, 巡检重新投递超时任务
	timeoutGrace = 10 * time.Second
	// sweepBatch 每次巡检最多重新投递的超时任务数
	sweepBatch = 100
)

// Redis key
const (
	// queueKeyPrefix 每种玩法一个有序集合, 成员为用户 ID, 分数为加入时间的毫秒时间戳
	queueKeyPrefix = "blindcrate:matchmaking:queue:"
	// queueUsersKey 哈希, 用户 ID -> 正在排队的玩法, 保证同一用户同时只在一个队列中
	queueUsersKey = "blindcrate:matchmaking:users"
	// queueOriginsKey 哈希, 用户 ID -> 匹配版本和来源(queueOrigin 的 JSON), 组局时用于去重和防串通
	queueOriginsKey = "blindcrate:matchmaking:origins"
	// queueModesKey 集合, 当前存在排队用户的玩法代码, 巡检直接读取而不扫描全库
	queueModesKey = "blindcrate:matchmaking:modes"
)

// 设备标识, 同一浏览器中登录的账号共用, 用于防串通
const (
	// deviceCookieName 设备标识的 cookie 名称
	deviceCookieName = "bc_device"
	// deviceCookieAge 设备标识的有效期, 秒
	deviceCookieAge = 365 * 24 * 60 * 60
)

// 操作日志的对象类型, 见 audit.Record
const (
	TargetMatch = "match"
)

// 操作日志的操作类型, 格式为 "模块.动作", 在 init 中登记
const (
	ActionMatchCancel = "admin.match_cancel"
)
