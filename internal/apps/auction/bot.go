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

package auction

import (
	"math/bits"
	"math/rand/v2"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"gorm.io/gorm"
)

// StrategyBasic 暗拍的基础策略, 见 decideBasic
const StrategyBasic = "auction_basic"

// 基础策略的估值方式, 越粗越容易看错
const (
	PerceptionSize    = "size"    // 按尺寸
	PerceptionArea    = "area"    // 按面积, 不分横竖和形状
	PerceptionQuality = "quality" // 不看尺寸, 扫出轮廓的也按全部藏品的平均价
)

// Observation 人机每轮决策时看到的信息, 与同座位的真人在这一轮出价时看到的相同:
// 当前拍品的拍卖规则(含扫描比例)和按格子大小推断的公示概率, 到这一轮为止扫出轮廓的藏品占的格子, 主持人对这个拍品已经公开的提示,
// 自己的剩余资金和出价, 其他人已公开的出价(前 N-1 轮每轮结束后公开), 之后的拍品按格子大小推断的期望价值;
// 不包含货仓价值、件数、品质、档次、藏品名称、提示的真假、主持人的性格和其他人当前轮的出价。策略不能修改观察。
type Observation struct {
	Round      int32             `json:"round"` // 第几轮, 大于规则的轮数时为加轮, 此时自己与其他可以出价的人并列最高
	Rules      venue.AuctionRule `json:"rules"`
	Grid       venue.Grid        `json:"grid"`
	Footprints []Footprint       `json:"footprints"` // 到这一轮为止扫出轮廓的藏品占的格子
	Hints      []HintView        `json:"hints"`      // 主持人对这个拍品已经公开的提示, 按轮次, 没有主持人时为空; 是否属实仓库结束后才公开, 这里没有
	Odds       []venue.PieceOdds `json:"odds"`       // 按公示概率算出的藏品分布, 多档次时按格子大小推断的各档次混合
	Carry      int64             `json:"carry"`      // 剩余资金, 这个拍品出价的上限
	Bid        int64             `json:"bid"`        // 自己在这个拍品的当前出价, 0 表示还没出过价
	Others     []int64           `json:"others"`     // 其他座位已公开的出价, 按座位, 不含自己; 第 1 轮全为 0, 最后一轮和加轮为第 N-1 轮结束时的
	Future     int64             `json:"future"`     // 之后的拍品按格子大小推断的期望价值之和, 最后一个拍品为 0
	LotsLeft   int32             `json:"lots_left"`  // 之后还有几个拍品
	Seed       int64             `json:"seed"`       // 这个人机在这一局的随机种子, 用于整局不变的个性, 如估值偏高还是偏低

	oddsModel      *oddsModel           // 模拟时复用预计算的估值模型, 不参与序列化
	appraisalCache *roundAppraisalCache // 模拟时同轮同参数人机复用公开信息估值, 不参与序列化
}

// appraisalKey 决定公开信息估值的策略参数组合
type appraisalKey struct {
	perception     string
	countInference int32
	hintTrust      int32
}

// roundAppraisalCache 单轮内按策略参数缓存公开信息估值, 避免同轮多个人机重复计算相同 belief
type roundAppraisalCache struct {
	entries [playerCount]struct {
		key   appraisalKey
		value float64
	}
	count int
}

// Decision 人机一轮的决策
type Decision struct {
	Bid      int64 `json:"bid"`      // 出价, 不高于当前出价或低于起拍价时为不加价, 超过带入资金时按带入资金
	Estimate int64 `json:"estimate"` // 对货仓价值的估值, 只用于后台复盘
}

// basicParams 基础策略的参数, 系数和概率都是基点
type basicParams struct {
	Perception     string `json:"perception" label:"估值方式" options:"size:按尺寸,area:按面积,quality:不看尺寸" binding:"oneof=size area quality"`
	CountInference int32  `json:"count_inference" label:"件数推断" unit:"bp" help:"扫出的轮廓比预期多说明货仓里东西多, 少说明东西少: 没扫出的部分按 期望件数 × (1 - 推断) + 扫出的件数 ÷ 扫出的概率 × 推断 估算; 0 表示不推断, 不管扫出几件都按期望件数" binding:"min=0,max=10000"`
	HintTrust      int32  `json:"hint_trust" label:"提示信任度" unit:"bp" help:"认为主持人的提示有多大可能是真的, 按它修正估值; 0 表示不看提示, 10000 表示全信; 信得越多估值越准, 被说错的提示带偏得也越多" binding:"min=0,max=10000"`
	Bias           int32  `json:"bias" label:"估值偏差" unit:"bp" help:"每局的估值在 ± 偏差内随机偏高或偏低, 整局不变" binding:"min=0,max=5000"`
	OpenFactor     int32  `json:"open_factor" label:"首轮系数" unit:"bp" help:"第 1 轮按估值 × 首轮系数出价, 之后逐轮增加, 最后一轮为末轮系数" binding:"min=100,max=15000"`
	CloseFactor    int32  `json:"close_factor" label:"末轮系数" unit:"bp" binding:"min=100,max=15000"`
	MaxFactor      int32  `json:"max_factor" label:"上限系数" unit:"bp" help:"出价不超过估值 × 上限系数" binding:"min=100,max=15000"`
	Jitter         int32  `json:"jitter" label:"出价浮动" unit:"bp" help:"每轮按系数算出的出价在 ± 浮动内随机" binding:"min=0,max=5000"`
	JumpChance     int32  `json:"jump_chance" label:"抢拍概率" unit:"bp" help:"第 1 轮直接按估值 × 抢拍系数出价的概率, 用于争取速胜" binding:"min=0,max=10000"`
	JumpFactor     int32  `json:"jump_factor" label:"抢拍系数" unit:"bp" binding:"min=100,max=15000"`
	Chase          int32  `json:"chase" label:"追价幅度" unit:"bp" help:"提示落后较多且上限够得着时, 出价追到反超所需的最低价之上这么多; 够不着时放弃" binding:"min=0,max=10000"`
	Guard          bool   `json:"guard" label:"防速胜" help:"最后一轮之前, 出价不低于上限 ÷ 本轮速胜倍率, 对手要速胜只能出到上限以上"`
	FollowRate     int32  `json:"follow_rate" label:"跟价概率" unit:"bp" help:"看到别人的公开出价高过自己时跟进的概率, 不跟进时只按轮次系数出价" binding:"min=0,max=10000"`
	FoldMargin     int32  `json:"fold_margin" label:"放弃幅度" unit:"bp" help:"别人的公开出价超过自己的估值这么多时放弃这个拍品, 不再加价" binding:"min=0,max=10000"`
	BudgetPace     int32  `json:"budget_pace" label:"预算系数" unit:"bp" help:"多拍品时这个拍品最多花剩余资金 × 估值 ÷ (估值 + 后面拍品的期望) × 预算系数, 最后一个拍品可以花完; 0 表示不看预算" binding:"min=0,max=30000"`
}

// Validate 系数需满足首轮 ≤ 末轮 ≤ 上限
func (p *basicParams) Validate(*gorm.DB) (string, error) {
	if p.OpenFactor > p.CloseFactor || p.CloseFactor > p.MaxFactor {
		return BotFactorsInvalid, nil
	}
	return "", nil
}

// registerStrategies 注册人机的决策策略, 在 init 中调用
func registerStrategies() {
	bot.RegisterStrategy(StrategyBasic, "暗拍基础策略",
		"按公开信息估值: 扫出轮廓的藏品按尺寸取地图公示概率下的平均回收价, 没扫出的按期望价值折算, 再按扫出的件数和主持人的提示修正; 按轮次逐步加价, 看公开出价追价或放弃, 多拍品时按预算分配资金",
		basicParams{
			Perception:     PerceptionSize,
			CountInference: 3000,
			HintTrust:      8000,
			Bias:           1000,
			OpenFactor:     4200,
			CloseFactor:    7800,
			MaxFactor:      8800,
			Jitter:         300,
			JumpChance:     0,
			JumpFactor:     9000,
			Chase:          1500,
			Guard:          true,
			FollowRate:     10000,
			FoldMargin:     1000,
			BudgetPace:     25000,
		}, decideBasic)
}

// decideBasic 基础策略
//
//   - 估值: 按公开信息估算货仓价值(见 appraise), 再按种子偏高或偏低, 偏差在 ± Bias 内且整局不变;
//     每次再扫描和每条提示都是新的公开信息, 估值随轮次变化
//   - 上限: min(估值 × 上限系数, 剩余资金, 预算), 低于起拍价或不高于当前出价时不再加价;
//     预算 = 剩余资金 × 估值 ÷ (估值 + 后面拍品的期望) × 预算系数, 最后一个拍品和预算系数为 0 时不限
//   - 抢拍: 第 1 轮有 JumpChance 的概率按估值 × 抢拍系数出价
//   - 按轮次: 估值 × 本轮系数 × (1 ± 浮动), 系数从首轮系数逐轮线性增加到末轮系数
//   - 看公开出价: 别人的最高价超过估值 × (1 + 放弃幅度)或上限时放弃; 否则按跟价概率跟进:
//     落后较多(最高价不低于自己的 hintFarRatio 倍)时追到最高价之上 Chase, 小幅落后时追到最高价之上 3%-10%,
//     并列加价 3%-10%; 领先较多时只加一半
//   - 防速胜: 最后一轮之前, 出价不低于上限 ÷ 本轮速胜倍率
//   - 加轮: 在当前出价和上限之间加 30%-70%
func decideBasic(obs Observation, p *basicParams, rng *rand.Rand) Decision {
	rules := &obs.Rules
	var appraisal float64
	if obs.oddsModel != nil {
		if c := obs.appraisalCache; c != nil {
			key := appraisalKey{p.Perception, p.CountInference, p.HintTrust}
			hit := false
			for i := range c.count {
				if c.entries[i].key == key {
					appraisal = c.entries[i].value
					hit = true
					break
				}
			}
			if !hit {
				appraisal = appraiseWithModel(obs.oddsModel, obs.Footprints, obs.Hints, hiddenShare(rules, obs.Round), p)
				if c.count < len(c.entries) {
					c.entries[c.count].key = key
					c.entries[c.count].value = appraisal
					c.count++
				}
			}
		} else {
			appraisal = appraiseWithModel(obs.oddsModel, obs.Footprints, obs.Hints, hiddenShare(rules, obs.Round), p)
		}
	} else {
		appraisal = appraise(obs.Odds, obs.Footprints, obs.Hints, hiddenShare(rules, obs.Round), p)
	}
	var bias int64
	if p.Bias > 0 {
		bias = pcgInt64N(uint64(obs.Seed), 0, 2*int64(p.Bias)+1) - int64(p.Bias)
	}
	estimate := int64(appraisal * float64(venue.BasisPoints+bias) / venue.BasisPoints)
	decision := Decision{Estimate: estimate}
	carry := obs.Carry
	limit := min(scale(estimate, int64(p.MaxFactor)), carry)
	if p.BudgetPace > 0 && obs.LotsLeft > 0 && estimate > 0 {
		limit = min(limit, budget(carry, estimate, obs.Future, int64(p.BudgetPace)))
	}
	if limit < rules.StartPrice || limit <= obs.Bid {
		return decision
	}
	var best int64
	for _, b := range obs.Others {
		if b > best {
			best = b
		}
	}
	if best > scale(estimate, venue.BasisPoints+int64(p.FoldMargin)) || best >= limit {
		return decision
	}

	previous := obs.Bid
	var target int64
	switch {
	case obs.Round > rules.Rounds:
		target = previous + scale(limit-previous, between(rng, 3000, 7000))
	case obs.Round == 1 && rng.Int64N(venue.BasisPoints) < int64(p.JumpChance):
		target = scale(estimate, int64(p.JumpFactor))
	default:
		factor := p.CloseFactor
		if rules.Rounds > 1 {
			factor = p.OpenFactor + (p.CloseFactor-p.OpenFactor)*(obs.Round-1)/(rules.Rounds-1)
		}
		target = scale(scale(estimate, int64(factor)), venue.BasisPoints+spread(rng, p.Jitter))
		if best > 0 && rng.Int64N(venue.BasisPoints) < int64(p.FollowRate) {
			switch {
			case best*venue.BasisPoints >= previous*hintFarRatio:
				target = max(target, scale(best+1, venue.BasisPoints+int64(p.Chase)))
			case best > previous:
				target = max(target, scale(best+1, venue.BasisPoints+between(rng, 300, 1000)))
			case best == previous:
				target = max(target, scale(previous, venue.BasisPoints+between(rng, 300, 1000)))
			}
		}
		if previous > 0 && previous*venue.BasisPoints >= best*hintFarRatio {
			target = previous + (target-previous)/2
		}
	}
	// 速胜倍率只有最后一轮之前的轮次有
	if p.Guard && obs.Round >= 1 && int(obs.Round) <= len(rules.QuickWin) {
		target = max(target, ceilDiv(limit*venue.BasisPoints, int64(rules.QuickWin[obs.Round-1])))
	}
	target = min(max(target, rules.StartPrice), limit)
	if target > previous {
		decision.Bid = target
	}
	return decision
}

// budget 多拍品时这个拍品的预算: 剩余资金按估值占当前和后面拍品期望的比例分, 再乘预算系数(基点)
func budget(carry, estimate, future, pace int64) int64 {
	share := float64(carry) * float64(estimate) / float64(estimate+max(future, 0))
	return min(int64(share*float64(pace)/venue.BasisPoints), carry)
}

// scale v × 系数, 系数为基点
func scale(v, factor int64) int64 {
	return v * factor / venue.BasisPoints
}

// spread [-n, n] 内均匀随机
func spread(rng *rand.Rand, n int32) int64 {
	return rng.Int64N(2*int64(n)+1) - int64(n)
}

// between [low, high] 内均匀随机
func between(rng *rand.Rand, low, high int64) int64 {
	return low + rng.Int64N(high-low+1)
}

// ceilDiv a ÷ b 向上取整, a、b 都是正数
func ceilDiv(a, b int64) int64 {
	return (a + b - 1) / b
}

// pcgInt64N 与 rand.New(rand.NewPCG(seed1, seed2)).Int64N(n) 返回相同的 [0, n) 随机数, 在栈上完成不逃逸到堆
func pcgInt64N(seed1, seed2 uint64, n int64) int64 {
	if n <= 1 {
		return 0
	}
	var pcg rand.PCG
	pcg.Seed(seed1, seed2)
	un := uint64(n)
	if un&(un-1) == 0 {
		return int64(pcg.Uint64() & (un - 1))
	}
	hi, lo := bits.Mul64(pcg.Uint64(), un)
	if lo < un {
		thresh := -un % un
		for lo < thresh {
			hi, lo = bits.Mul64(pcg.Uint64(), un)
		}
	}
	return int64(hi)
}
