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
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"gorm.io/gorm"
)

type purchaseParams struct {
	Product string `json:"product" label:"商品" input:"shop_item" binding:"required,max=32"`
	Period  string `json:"period" label:"周期" input:"period" binding:"max=16"`
}

func (p purchaseParams) CheckParams() string {
	if !codePattern.MatchString(p.Product) {
		return "商品代码格式错误"
	}
	return condition.CheckPeriod(p.Period)
}

func (p purchaseParams) Validate(tx *gorm.DB) (string, error) {
	var count int64
	if err := tx.Model(&Item{}).Where("code = ?", p.Product).Count(&count).Error; err != nil {
		return "", err
	}
	if count == 0 {
		return ItemNotFound, nil
	}
	return "", nil
}

func init() {
	resource.Register(&resource.Default, "shop_item", resource.Source[resource.Code]{Namespace: cache.NamespaceShopItems, List: func(tx *gorm.DB) ([]resource.Choice, error) {
		var rows []Item
		if err := tx.Select("code", "name").Order("name, id").Find(&rows).Error; err != nil {
			return nil, err
		}
		options := make([]resource.Choice, len(rows))
		for i, it := range rows {
			options[i] = resource.Choice{Value: resource.Code(it.Code), Label: it.Name, Hint: it.Code}
		}
		return options, nil
	}})
	condition.RegisterLookup(engine.Fact[purchaseParams, int64]{
		Key: "shop.purchases", Label: "商品购买份数", Category: "商城", Kind: engine.Integer,
		Description: "按购买份数统计，退款扣回原购买周期的份数",
		Describe: func(p purchaseParams) string {
			return condition.PeriodText(p.Period) + "购买「" + p.Product + "」份数"
		},
	}, func(p purchaseParams) engine.Dependency {
		return condition.StatDependency(Metric(p.Product), stats.ScopeAll, p.Period)
	})
}
