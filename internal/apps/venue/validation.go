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

package venue

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/bot"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/params"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

// codePattern 地图代码, 小写字母、数字和下划线; 玩法代码最长 32, 需要留出 "ranked:" 前缀
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,24}$`)

// modeNames 模式的展示名称
var modeNames = map[string]string{
	ModePve:    "人机",
	ModeAI:     "AI",
	ModeRanked: "排位",
}

// InvalidError 地图配置不合法, Error 返回的提示可以直接展示给管理员
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string { return e.Reason }

// Kind 错误的类别, 见 fault
func (e *InvalidError) Kind() fault.Kind { return fault.KindInvalid }

// invalid 生成 *InvalidError
func invalid(format string, args ...any) error {
	if len(args) == 0 {
		return &InvalidError{Reason: format}
	}
	return &InvalidError{Reason: fmt.Sprintf(format, args...)}
}

// ValidateConfig 校验并规范化地图的基本格式、规则和数据库引用(货币、物品、条件、人机风格、可用道具、主持人品质和掉落池),
// 在写事务内调用时会对引用的人机风格和品质加共享锁, 防止提交前被并发删除; 不执行蒙特卡洛模拟
func ValidateConfig(tx *gorm.DB, v *Venue) error {
	_, err := validateConfig(tx, v)
	return err
}

// validateConfig 执行全部格式、规则与数据库引用校验, 并构建货仓生成器
func validateConfig(tx *gorm.DB, v *Venue) (*Lineup, error) {
	if !codePattern.MatchString(v.Code) {
		return nil, invalid(CodeInvalid)
	}
	if n := utf8.RuneCountInString(v.Name); n < 1 || n > 64 {
		return nil, invalid(NameInvalid)
	}
	if err := checkCurrencies(tx, []string{v.BidCurrency}); err != nil {
		return nil, err
	}
	if err := validateEntryCost(tx, v); err != nil {
		return nil, err
	}
	if v.Requirements == nil {
		v.Requirements = []condition.Condition{}
	}
	if err := condition.Validate(tx, v.Requirements); err != nil {
		var conditionErr *condition.InvalidError
		if errors.As(err, &conditionErr) {
			return nil, invalid(RequirementInvalid, conditionErr.Error())
		}
		return nil, err
	}
	if err := validateRules(v); err != nil {
		return nil, err
	}
	if err := validateBots(tx, v); err != nil {
		return nil, err
	}
	if err := validateConsumables(tx, v); err != nil {
		return nil, err
	}
	if err := validateHost(tx, v); err != nil {
		return nil, err
	}
	return NewLineup(tx, v)
}

// Validate 保存地图前校验配置, 并模拟 SimulationRuns 个货仓, 把结果写入 v.Simulation;
// 再按排位模式的价值分布推导拍卖的金额和比例写入 v.Auction, 由注册的 Balancer 验算对局, 结果写入 v.Simulation.Balance
//
// 配置不合法、摆放失败率超过 1% 或启用的地图验算未通过时返回 *InvalidError, 提示可以直接展示; 其他错误为查库失败等内部错误。
// 名称等文本字段需要调用方先去掉首尾空白。
func Validate(tx *gorm.DB, v *Venue) error {
	lineup, err := validateConfig(tx, v)
	if err != nil {
		return err
	}
	codes := make([]string, len(v.Lots.Tiers))
	for i := range v.Lots.Tiers {
		codes[i] = v.Lots.Tiers[i].Code
	}
	ranked, pve, tierStats := lineup.SimulateAll(SimulationRuns, v.Pve.ValueFactor, codes)
	v.Simulation = Simulation{
		Runs:        SimulationRuns,
		Ranked:      ranked,
		Pve:         pve,
		Tiers:       tierStats,
		SimulatedAt: time.Now(),
	}
	rates := []int32{v.Simulation.Ranked.FailureRate, v.Simulation.Pve.FailureRate}
	for _, t := range v.Simulation.Tiers {
		rates = append(rates, t.Ranked.FailureRate, t.Pve.FailureRate)
	}
	if rate := slices.Max(rates); rate > maxFailureRate {
		return invalid(FailureRateTooHigh, float64(rate)/100)
	}
	if v.Simulation.Ranked.Mean <= 0 {
		return invalid(ValueEmpty)
	}
	for _, t := range v.Simulation.Tiers {
		if t.Ranked.Mean <= 0 {
			return invalid(ValueEmpty)
		}
	}

	rule, err := settings.Balance.Load(tx)
	if err != nil {
		return err
	}
	v.Calibrate(rule)
	if balancer == nil {
		return nil
	}
	balance, err := balancer(tx, v, lineup, rule)
	if err != nil {
		return err
	}
	balance.judge(v, rule)
	v.Simulation.Balance = balance
	if v.IsEnabled && !balance.Passed {
		return invalid(BalanceFailed, balance.failures())
	}
	return nil
}

// validateEntryCost 入场代价的数量需为正数, 货币需存在且不是出价货币(出价货币的入场费自动计算), 物品需未删除; 校验后合并同类项
func validateEntryCost(tx *gorm.DB, v *Venue) error {
	cost := v.EntryCost
	if len(cost.Currencies)+len(cost.Items) > maxEntryCostLines {
		return invalid(EntryCostTooMany)
	}
	for _, line := range cost.Currencies {
		if line.Amount <= 0 {
			return invalid(EntryCostInvalid)
		}
		if line.Currency == v.BidCurrency {
			return invalid(EntryCostBidMoney)
		}
	}
	for _, line := range cost.Items {
		if line.Quantity <= 0 {
			return invalid(EntryCostInvalid)
		}
	}
	normalized, err := cost.Normalize()
	if err != nil {
		return &InvalidError{Reason: err.Error()}
	}

	codes := make([]string, len(normalized.Currencies))
	for i, line := range normalized.Currencies {
		codes[i] = line.Currency
	}
	if err := checkCurrencies(tx, codes); err != nil {
		return err
	}
	if len(normalized.Items) > 0 {
		itemIDs := make([]uint64, len(normalized.Items))
		for i, line := range normalized.Items {
			itemIDs[i] = line.ItemID
		}
		var count int64
		if err := tx.Model(&item.Item{}).Where("id IN ?", itemIDs).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(itemIDs)) {
			return invalid(item.ItemNotFound)
		}
	}
	v.EntryCost = normalized
	return nil
}

// checkCurrencies 货币需存在
func checkCurrencies(tx *gorm.DB, codes []string) error {
	if len(codes) == 0 {
		return nil
	}
	codes = slices.Compact(slices.Sorted(slices.Values(codes)))
	var count int64
	if err := tx.Model(&wallet.Currency{}).Where("code IN ?", codes).Count(&count).Error; err != nil {
		return err
	}
	if count != int64(len(codes)) {
		return invalid(wallet.CurrencyNotFound)
	}
	return nil
}

// validateRules 按 binding 规则校验各项参数, 再检查字段之间的关系
func validateRules(v *Venue) error {
	type section struct {
		name  string
		value any
	}
	for _, section := range []section{
		{"仓库", &v.Lots},
		{"拍卖参数", &v.Auction},
		{"人机风格", &v.Bots},
		{"人机模式", &v.Pve},
		{"道具规则", &v.Consumables},
		{"主持人", &v.Host},
	} {
		if err := params.ValidateStruct(section.value); err != nil {
			return invalid(RuleInvalid, section.name, err.Error())
		}
	}

	if err := validateLots(&v.Lots); err != nil {
		return err
	}
	if len(v.Auction.QuickWin) != int(v.Auction.Rounds)-1 {
		return invalid(QuickWinInvalid, v.Auction.Rounds-1)
	}
	return nil
}

// validateDepot 档位的次数范围需合法, 至少能抽到一件; 没有提交时为 null 的数量波动写为空列表
func validateDepot(w *DepotRule) error {
	if w.Swings == nil {
		w.Swings = []Swing{}
	}
	var maxTimes int32
	for i, slot := range w.Slots {
		if slot.Min > slot.Max {
			return invalid(SlotRangeInvalid, i+1)
		}
		maxTimes += slot.Max
	}
	if maxTimes == 0 {
		return invalid(SlotsEmpty)
	}
	return nil
}

// validateLots 最少拍品数不能超过最多, 档次代码不能重复; 每个档次的货仓规则见 validateDepot
func validateLots(r *LotRule) error {
	if r.Min > r.Max {
		return invalid(LotRangeInvalid)
	}
	codes := map[string]bool{}
	for i := range r.Tiers {
		t := &r.Tiers[i]
		if codes[t.Code] {
			return invalid(TierDuplicate, t.Code)
		}
		codes[t.Code] = true
		if err := validateDepot(&t.Depot); err != nil {
			return invalid(TierInvalid, t.Name, err.Error())
		}
	}
	return nil
}

// validateBots 开放的模式至少配置一种人机风格, 风格不能重复且需存在; 校验后没有配置的模式写为空列表
func validateBots(tx *gorm.DB, v *Venue) error {
	modes := []struct {
		mode    string
		enabled bool
		weights *[]bot.Weight
	}{
		{ModePve, v.PveEnabled, &v.Bots.Pve},
		{ModeRanked, v.RankedEnabled, &v.Bots.Ranked},
	}
	for _, m := range modes {
		if *m.weights == nil {
			*m.weights = []bot.Weight{}
		}
		if m.enabled && len(*m.weights) == 0 {
			return invalid(BotsEmpty, ModeName(m.mode))
		}
		reason, err := bot.CheckWeights(tx, *m.weights)
		if err != nil {
			return err
		}
		if reason != "" {
			return invalid(BotsInvalid, ModeName(m.mode), reason)
		}
	}
	return nil
}

// validateConsumables 可用道具需为未删除且效果属于对局场景的物品; 校验后去掉重复的 ID
func validateConsumables(tx *gorm.DB, v *Venue) error {
	allowed := slices.Compact(slices.Sorted(slices.Values(v.Consumables.Allowed)))
	if allowed == nil {
		allowed = []uint64{}
	}
	v.Consumables.Allowed = allowed
	if len(allowed) == 0 {
		return nil
	}
	var items []item.Item
	if err := tx.Where("id IN ?", allowed).Find(&items).Error; err != nil {
		return err
	}
	found := make(map[uint64]*item.Item, len(items))
	for i := range items {
		found[items[i].ID] = &items[i]
	}
	for _, id := range allowed {
		target, ok := found[id]
		if !ok {
			return invalid(ConsumableNotFound, id)
		}
		if effect.SceneOf(target.Effect) != effect.SceneMatch {
			return invalid(ConsumableUnusable, target.Name)
		}
	}
	return nil
}

// validateHost 高品质需存在; 校验后去掉重复的性格, 没有配置时写为空列表
func validateHost(tx *gorm.DB, v *Venue) error {
	rule := &v.Host
	personas := []string{}
	for _, persona := range HostPersonas {
		if slices.Contains(rule.Personas, persona) {
			personas = append(personas, persona)
		}
	}
	rule.Personas = personas
	if rule.HighQuality == 0 {
		return nil
	}
	if err := item.CheckQuality(tx, rule.HighQuality); err != nil {
		if err.Error() == item.QualityNotFound {
			return invalid(HostQualityInvalid, rule.HighQuality)
		}
		return err
	}
	return nil
}
