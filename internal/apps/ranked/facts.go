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

package ranked

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

type afkParams struct {
	Venue  string `json:"venue" label:"地图" input:"venue" binding:"max=32"`
	Period string `json:"period" label:"周期" input:"period" binding:"max=16"`
}

func (p afkParams) CheckParams() string {
	return venue.CheckStatFilter(p.Venue, p.Period)
}

func (p afkParams) Validate(tx *gorm.DB) (string, error) {
	return venue.ValidateStatVenue(tx, p.Venue, "")
}

func init() {
	condition.RegisterScalar("ranked.rating", "当前段位分", "排位", engine.Integer, func(req engine.Request) (int64, error) {
		snap, err := loadRating(req.Tx, req.UserID, req.Now)
		return int64(snap.rating), err
	})
	condition.RegisterScalar("ranked.banned", "因挂机被禁赛", "排位", engine.Boolean, func(req engine.Request) (bool, error) {
		remaining, err := afkBanRemaining(db.TxContext(req.Tx), req.UserID)
		return remaining > 0, err
	})
	condition.RegisterLookup(engine.Fact[afkParams, int64]{
		Key: "ranked.afk", Label: "排位挂机次数", Category: "排位", Kind: engine.Integer,
		Describe: func(p afkParams) string { return condition.PeriodText(p.Period) + p.Venue + "排位挂机次数" },
	}, func(p afkParams) engine.Dependency {
		scope := stats.ScopeMode(venue.ModeRanked)
		if p.Venue != "" {
			scope = stats.ScopeVenueMode(p.Venue, venue.ModeRanked)
		}
		return condition.StatDependency(MetricAfk, scope, p.Period)
	})
}
