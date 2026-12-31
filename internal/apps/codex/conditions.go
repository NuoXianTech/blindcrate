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

package codex

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	resource "github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"gorm.io/gorm"
)

// 本文件是按图鉴进度检查的条件: 收集过某件物品、集齐某个收集组、收集了多少种藏品; 收集的算法与图鉴一致, 见包注释

func init() {
	resource.Register(&resource.Default, SourceSet, resource.Source[resource.Code]{Namespace: cache.NamespaceCodexSets, List: setOptions})
}

// setOptions 可以选的收集组, 按排序值和 ID; 停用的不能新选
func setOptions(tx *gorm.DB) ([]resource.Choice, error) {
	var sets []Set
	if err := tx.Select("code", "name", "is_enabled").Order("sort_order, id").Find(&sets).Error; err != nil {
		return nil, err
	}
	options := make([]resource.Choice, len(sets))
	for i, s := range sets {
		options[i] = resource.Choice{Value: resource.Code(s.Code), Label: s.Name, Hint: s.Code, Disabled: !s.IsEnabled}
	}
	return options, nil
}

// setCompletedParams 集齐收集组的参数
type setCompletedParams struct {
	Set string `json:"set" label:"收集组" binding:"required,max=32" input:"codex_set"`
}

// Validate 收集组必须存在
func (p *setCompletedParams) Validate(tx *gorm.DB) (string, error) {
	var count int64
	if err := tx.Model(&Set{}).Where("code = ?", p.Set).Count(&count).Error; err != nil {
		return "", err
	}
	if count == 0 {
		return SetNotFound, nil
	}
	return "", nil
}

// enabledMembers 物品中启用的藏品, 只有它们计入收集组的进度
func enabledMembers(tx *gorm.DB, itemIDs []uint64) ([]uint64, error) {
	if len(itemIDs) == 0 {
		return nil, nil
	}
	resolved, err := item.Resolve(tx, itemIDs)
	if err != nil {
		return nil, err
	}
	ids := make([]uint64, 0, len(itemIDs))
	for _, id := range itemIDs {
		it := resolved[id]
		if it != nil && !it.IsPlaceholder && it.Category == item.CategoryCollectible && it.IsEnabled {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
