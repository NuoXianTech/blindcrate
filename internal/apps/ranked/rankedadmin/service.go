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

package rankedadmin

import (
	"context"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/admin"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// queryRankedTiers 获取全部段位, 按分数线从低到高
func queryRankedTiers(ctx context.Context) ([]ranked.Tier, error) {
	return ranked.QueryTiers(db.DB(ctx))
}

// doCreateRankedTier 新建段位
func doCreateRankedTier(ctx context.Context, req *RankedTierRequest) (*ranked.Tier, error) {
	target := &ranked.Tier{}
	if err := applyRankedTier(target, req); err != nil {
		return nil, err
	}
	if err := admin.Create(ctx, target, ranked.TierRatingTaken); err != nil {
		return nil, err
	}
	cache.Invalidate(ctx, cache.NamespaceRankedTiers)
	return target, nil
}

// doUpdateRankedTier 修改段位, 返回修改后的段位和本次修改的字段, 没有任何字段变化时不写库
func doUpdateRankedTier(ctx context.Context, tierID uint64, req *RankedTierRequest) (*ranked.Tier, map[string]interface{}, error) {
	target, changes, err := admin.Update(ctx, tierID, ranked.TierNotFound, ranked.TierRatingTaken, func(_ *gorm.DB, target *ranked.Tier) error {
		return applyRankedTier(target, req)
	}, rankedTierFields)
	if err == nil && len(changes) > 0 {
		cache.Invalidate(ctx, cache.NamespaceRankedTiers)
	}
	return target, changes, err
}

// doDeleteRankedTier 删除段位, 段位分不受影响
func doDeleteRankedTier(ctx context.Context, tierID uint64) (*ranked.Tier, error) {
	target, err := admin.Delete[ranked.Tier](ctx, tierID, ranked.TierNotFound, nil)
	if err == nil {
		cache.Invalidate(ctx, cache.NamespaceRankedTiers)
	}
	return target, err
}

// lockRankedTier 锁定段位, 防止并发修改和删除互相覆盖
func lockRankedTier(tx *gorm.DB, target *ranked.Tier, tierID uint64) error {
	return admin.LockByID(tx, target, tierID, ranked.TierNotFound)
}

// applyRankedTier 写入段位字段并校验, 颜色统一为小写
func applyRankedTier(target *ranked.Tier, req *RankedTierRequest) error {
	target.Name = strings.TrimSpace(req.Name)
	target.MinRating = req.MinRating
	target.Color = strings.ToLower(req.Color)
	return ranked.ValidateTier(target)
}

// rankedTierFields 段位可修改的字段, 用于操作日志
func rankedTierFields(target *ranked.Tier) map[string]interface{} {
	return map[string]interface{}{
		"name":       target.Name,
		"min_rating": target.MinRating,
		"color":      target.Color,
	}
}
