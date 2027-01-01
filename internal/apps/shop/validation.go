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

package shop

import (
	"errors"
	"regexp"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"gorm.io/gorm"
)

// codePattern 商品代码, 小写字母、数字和下划线; 拼上前缀后不能超过 stats.metric 的长度
var codePattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

func ValidCode(code string) bool { return codePattern.MatchString(code) }

// Metric 商品的限购计数指标, 如 shop_buy:potion; 范围为 stats.ScopeAll
func Metric(code string) string {
	return metricPrefix + code
}

// Validate 保存商品前校验配置, 校验后合并价格和商品中的同类项
//
// 配置不合法时返回 fault.KindInvalid 错误; 其他错误为查库失败等内部错误。名称等文本字段需要调用方先去掉首尾空白。
func Validate(tx *gorm.DB, it *Item) error {
	if !ValidCode(it.Code) {
		return fault.Invalid(CodeInvalid)
	}
	if n := utf8.RuneCountInString(it.Name); n < 1 || n > 64 {
		return fault.Invalid(NameInvalid)
	}
	if utf8.RuneCountInString(it.Tab) > maxTabLength {
		return fault.Invalid(TabInvalid)
	}
	var err error
	if it.Goods, err = checkBundle(tx, it.Goods); err != nil {
		return err
	}
	if it.Goods.IsEmpty() {
		return fault.Invalid(GoodsEmpty)
	}
	if it.Price, err = checkBundle(tx, it.Price); err != nil {
		return err
	}
	if it.OriginalPrice, err = checkBundle(tx, it.OriginalPrice); err != nil {
		return err
	}
	for _, limit := range []int64{it.Limits.Total, it.Limits.Daily, it.Limits.Season} {
		if limit < 0 || limit > maxLimit {
			return fault.Invalid(LimitInvalid)
		}
	}
	if it.Stock != nil && (*it.Stock < 0 || *it.Stock > maxLimit) {
		return fault.Invalid(LimitInvalid)
	}
	if it.StartsAt != nil && it.EndsAt != nil && !it.EndsAt.After(*it.StartsAt) {
		return fault.Invalid(TimeInvalid)
	}
	if err := it.Requirements.Validate(tx, condition.Purchase); err != nil {
		var conditionErr *engine.Problem
		if errors.As(err, &conditionErr) {
			return fault.Invalid(RequirementInvalid, conditionErr.Error())
		}
		return err
	}
	return nil
}

// bundleReasons reward.Check 的提示 -> 商城的说法, 没有列出的原样展示
var bundleReasons = map[string]string{
	reward.LinesTooMany:     LinesTooMany,
	reward.AmountInvalid:    AmountInvalid,
	reward.CurrencyNotFound: CurrencyNotFound,
	reward.ItemsNotFound:    ItemsNotFound,
}

// checkBundle 用 reward.Check 校验价格或商品, 提示换成商城的说法; 已停用的货币和已下架的物品可以保存, 购买时才拒绝
func checkBundle(tx *gorm.DB, b reward.Bundle) (reward.Bundle, error) {
	normalized, err := reward.Check(tx, b)
	var invalid *reward.InvalidError
	if errors.As(err, &invalid) {
		if reason, ok := bundleReasons[invalid.Reason]; ok {
			return reward.Bundle{}, fault.Invalid(reason)
		}
		return reward.Bundle{}, fault.Invalid(invalid.Reason)
	}
	return normalized, err
}
