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
	"context"
	"slices"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

// QueryVenues 获取启用的地图, 按排序值和 ID 排列, 附带用户对入场条件的达成情况
func QueryVenues(ctx context.Context, userID uint64) ([]VenueView, error) {
	tx := db.DB(ctx)
	venues, err := CachedEnabled(tx)
	if err != nil {
		return nil, err
	}
	views := make([]VenueView, len(venues))
	if len(venues) == 0 {
		return views, nil
	}
	costs, err := resolveCosts(tx, venues)
	if err != nil {
		return nil, err
	}
	reqGroups := make([]condition.Rule, len(venues))
	for i := range venues {
		reqGroups[i] = venues[i].Requirements
	}
	now := time.Now()
	batchRules, err := condition.Prepare(tx, userID, condition.Entry, now, reqGroups)
	if err != nil {
		return nil, err
	}
	capsBatch, err := pveProfitCapsBatch(tx, userID, venues, now)
	if err != nil {
		return nil, err
	}
	for i := range venues {
		progress, err := batchRules.Explain(i)
		if err != nil {
			return nil, err
		}
		views[i] = newView(&venues[i], costs, capsBatch[i], progress)
	}
	return views, nil
}

// QueryVenue 获取一张启用的地图的详情, 不存在或已停用时返回 VenueNotFound
func QueryVenue(ctx context.Context, userID uint64, code string) (*VenueDetail, error) {
	tx := db.DB(ctx)
	v, ok, err := CachedByCode(tx, code, false)
	if err != nil {
		return nil, err
	}
	if !ok || !v.IsEnabled {
		return nil, fault.NotFound(VenueNotFound)
	}
	costs, err := resolveCosts(tx, []Venue{*v})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	caps, err := PveProfitCaps(tx, userID, v, now)
	if err != nil {
		return nil, err
	}
	batchRules, err := condition.Prepare(tx, userID, condition.Entry, now, []condition.Rule{v.Requirements})
	if err != nil {
		return nil, err
	}
	progress, err := batchRules.Explain(0)
	if err != nil {
		return nil, err
	}

	detail := &VenueDetail{VenueView: newView(v, costs, caps, progress), LotSlots: []GridOdds{}}
	weights := map[Grid]int64{}
	for _, t := range v.Lots.Tiers {
		weights[t.Depot.Grid] += int64(t.Weight)
	}
	for _, t := range v.Lots.Tiers {
		grid := t.Depot.Grid
		i := slices.IndexFunc(detail.LotSlots, func(g GridOdds) bool { return g.Grid == grid })
		if i < 0 {
			detail.LotSlots = append(detail.LotSlots, GridOdds{Grid: grid, Variants: []VariantOdds{}})
			i = len(detail.LotSlots) - 1
		}
		slots, err := slotOdds(ctx, t.Depot.Slots)
		if err != nil {
			return nil, err
		}
		share := int32(int64(t.Weight) * BasisPoints / max(weights[grid], 1))
		detail.LotSlots[i].Variants = append(detail.LotSlots[i].Variants, VariantOdds{Share: share, Slots: slots})
	}
	return detail, nil
}
