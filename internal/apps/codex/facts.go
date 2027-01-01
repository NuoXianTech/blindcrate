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
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
)

func collectedKinds(req engine.Request) (int64, error) {
	var count int64
	err := req.Tx.Model(&inventory.UserItem{}).
		Joins("JOIN items ON items.id = inventory_items.item_id AND items.deleted_at IS NULL").
		Where("inventory_items.user_id = ? AND items.category = ? AND items.is_enabled", req.UserID, item.CategoryCollectible).
		Count(&count).Error
	return count, err
}

// 一次取出所有收集组的有效成员与持有历史，忽略停用、删除和空组。
func completedSets(req engine.Request, codes []string) (map[string]bool, error) {
	result := make(map[string]bool, len(codes))
	for _, code := range codes {
		result[code] = false
	}
	var rows []struct {
		Code     string
		Complete bool
	}
	err := req.Tx.Model(&Set{}).
		Select("codex_sets.code, bool_and(inv.item_id IS NOT NULL) AS complete").
		Joins("CROSS JOIN LATERAL jsonb_array_elements_text(codex_sets.item_ids) AS member(id)").
		Joins("JOIN items ON items.id = member.id::bigint AND items.category = ? AND items.is_enabled AND items.deleted_at IS NULL", item.CategoryCollectible).
		Joins("LEFT JOIN inventory_items inv ON inv.item_id = items.id AND inv.user_id = ?", req.UserID).
		Where("codex_sets.code IN ? AND codex_sets.is_enabled", codes).Group("codex_sets.code").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.Code] = row.Complete
	}
	return result, nil
}

func init() {
	condition.RegisterScalar("codex.count", "已收集藏品种数", "图鉴", engine.Integer, collectedKinds)
	engine.RegisterProvider(&condition.Providers, "codex", completedSets)
	condition.RegisterLookup(engine.Fact[setCompletedParams, bool]{
		Key: "codex.completed", Label: "集齐收集组", Category: "图鉴", Kind: engine.Boolean,
		Describe: func(p setCompletedParams) string { return "集齐收集组「" + p.Set + "」" },
	}, func(p setCompletedParams) engine.Dependency { return engine.Dependency{Source: "codex", Key: p.Set} })
}
