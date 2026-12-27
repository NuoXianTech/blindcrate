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

// Package venue 地图(拍卖场): 管理员在后台配置的货仓掉落、入场条件和代价、拍卖参数、人机风格
//
// 每张地图对应两种玩法 pve:<代码> 和 ranked:<代码>, 由拍卖模块提供; 开局时快照地图配置, 之后修改地图不影响进行中的对局。
//   - 保存: 先调用 Validate 校验配置, 它会模拟 SimulationRuns 个货仓, 摆放失败率过高时拒绝, 并把价值分布写入 Simulation;
//     再按价值分布推导拍卖的金额和比例, 由拍卖模块验算对局(见 RegisterBalancer), 验算未通过的地图不能启用
//   - 开局: NewGenerator 读取掉落池和物品, Generate 抽取藏品并摆进格子
//   - 展示: 玩家看到启用的地图、入场条件的进度和期望价值区间, 详情中附带各档位掉落池的公示概率
//
// 比例都按基点(万分之一)存储, 如速胜倍率 20000 表示 2 倍。
package venue

// 模式, 拼进玩法代码和统计范围
const (
	ModeAI     = "ai"     // 四名玩家的智能体，使用人机地图和收益上限
	ModePve    = "pve"    // 人机模式, 1 个真人和 3 个人机
	ModeRanked = "ranked" // 排位模式, 至少 2 个真人, 不够时用人机补齐
)

// ImagePurpose 地图封面的上传用途, 只有管理员可以上传, 见 upload.RegisterPurpose
const ImagePurpose = "venue"

const (
	// SimulationRuns 保存地图时模拟的货仓数
	SimulationRuns = 10000
	// maxFailureRate 模拟时允许的摆放失败率, 基点
	maxFailureRate = 100
	// maxEntryCostLines 入场代价最多的行数
	maxEntryCostLines = 8
)

// 主持人的性格, 决定提示说错时往哪边错
const (
	HostSteady  = "steady"  // 稳重: 撒谎率减半, 说错时随机偏高或偏低
	HostShowman = "showman" // 煽动: 说错时只往高了说, 热度高时撒谎率 × 1.5
	HostSly     = "sly"     // 狡黠: 说错时只往低了说, 热度低时撒谎率 × 1.5
)

// HostPersonas 全部性格, 按展示顺序
var HostPersonas = []string{HostSteady, HostShowman, HostSly}

// BasisPoints 基点的分母, 10000 表示 100%
const BasisPoints = 10000

// 验算的阵容
const (
	SquadHumans = "humans" // 4 个真人, 结构类闸门的参考阵容
	SquadRanked = "ranked" // 排位补人机: 2 个真人和 2 个人机
	SquadPve    = "pve"    // 人机模式: 1 个真人和 3 个人机
)

// 验算的闸门
const (
	CheckRounds       = "rounds"        // 轮数
	CheckGridWidth    = "grid_width"    // 货仓宽度
	CheckGridHeight   = "grid_height"   // 货仓高度
	CheckTopShare     = "top_share"     // 最贵一件占货仓价值的比例
	CheckPriceValue   = "price_value"   // 成交价 ÷ 货仓价值
	CheckBidCV        = "bid_cv"        // 出价离散度
	CheckSpeedWin     = "speed_win"     // 速胜率
	CheckAppraiseBias = "appraise_bias" // 人机估值 ÷ 货仓价值
	CheckSeatEV       = "seat_ev"       // 每个真人席位的平均盈亏
	CheckWinRate      = "win_rate"      // 有人机时每个真人席位拍下货仓的比例
	CheckSnipeEdge    = "snipe_edge"    // 有人机时盲狙比模拟真人每局多赚多少
	CheckCheapBlocked = "cheap_blocked" // 有人机时便宜货仓里真人拍不到(拍下只会亏)的比例
)

// 闸门数值的单位
const (
	UnitCount  = "count"  // 个数
	UnitBP     = "bp"     // 基点
	UnitAmount = "amount" // 出价货币的最小单位
)

// 操作日志的对象类型, 见 audit.Record
const (
	TargetVenue = "venue"
)

// 操作日志的操作类型, 格式为 "模块.动作", 在 init 中登记
const (
	ActionVenueCreate      = "admin.venue_create"
	ActionVenueUpdate      = "admin.venue_update"
	ActionVenueDelete      = "admin.venue_delete"
	ActionVenueRecalibrate = "admin.venue_recalibrate"
)
