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

package venueadmin

import (
	"context"
	"errors"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/admin"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// QueryVenues 获取地图列表, 不含已删除的地图
func QueryVenues(ctx context.Context, req *ListVenuesRequest) (int64, []venue.Venue, error) {
	query := db.WhereKeyword(db.DB(ctx).Model(&venue.Venue{}), req.Keyword, "code", "name")
	if req.IsEnabled != nil {
		query = query.Where("is_enabled = ?", *req.IsEnabled)
	}
	return db.Paginate[venue.Venue](query, req.Current, req.Size, "sort_order, id")
}

// doCreateVenue 校验并新建地图; 先在事务外完成蒙特卡洛验算, 再在短事务内加共享锁复核引用并写入
func doCreateVenue(ctx context.Context, req *VenueRequest) (*venue.Venue, error) {
	target := &venue.Venue{}
	ApplyVenue(target, req)
	if err := venue.Validate(db.DB(ctx), target); err != nil {
		return nil, err
	}
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := venue.ValidateConfig(tx, target); err != nil {
			return err
		}
		return tx.Create(target).Error
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, fault.Conflict(venue.CodeTaken)
		}
		return nil, err
	}
	cache.Invalidate(ctx, cache.NamespaceVenues)
	return target, nil
}

// doUpdateVenue 校验并修改地图, 返回修改后的地图和本次修改的字段; 没有任何字段变化时只更新模拟结果
//
// 蒙特卡洛验算在写事务外执行, 避免长时间持有地图行锁和外键共享锁; 落库短事务内加行锁并复核引用。
func doUpdateVenue(ctx context.Context, venueID uint64, req *VenueRequest) (*venue.Venue, map[string]interface{}, error) {
	var current venue.Venue
	if err := db.DB(ctx).First(&current, venueID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, fault.NotFound(venue.VenueNotFound)
		}
		return nil, nil, err
	}
	if req.Code != current.Code {
		return nil, nil, fault.Invalid(venue.CodeImmutable)
	}
	target := current
	ApplyVenue(&target, req)
	if err := venue.Validate(db.DB(ctx), &target); err != nil {
		return nil, nil, err
	}

	var changes map[string]interface{}
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		var locked venue.Venue
		if err := LockVenue(tx, &locked, venueID); err != nil {
			return err
		}
		if req.Code != locked.Code {
			return fault.Invalid(venue.CodeImmutable)
		}
		if err := venue.ValidateConfig(tx, &target); err != nil {
			return err
		}
		target.ID, target.CreatedAt = locked.ID, locked.CreatedAt
		changes = audit.Changes(venueFields(&locked), venueFields(&target))
		return tx.Save(&target).Error
	})
	if err != nil {
		return nil, nil, err
	}
	cache.Invalidate(ctx, cache.NamespaceVenues)
	return &target, changes, nil
}

// doDeleteVenue 软删除地图, 返回被删除的地图
func doDeleteVenue(ctx context.Context, venueID uint64) (*venue.Venue, error) {
	deleted, err := admin.Delete[venue.Venue](ctx, venueID, venue.VenueNotFound, nil)
	if err != nil {
		return nil, err
	}
	cache.Invalidate(ctx, cache.NamespaceVenues)
	return deleted, nil
}

// doSimulateVenue 按保存时的规则校验并模拟, 不保存; 验算未通过时不拒绝, 结果中可以看到未通过的闸门
func doSimulateVenue(ctx context.Context, req *VenueRequest) (*SimulateResponseData, error) {
	target := &venue.Venue{}
	ApplyVenue(target, req)
	// 按停用的草稿校验, 只有启用时验算未通过才拒绝
	target.IsEnabled = false
	if err := venue.Validate(db.DB(ctx), target); err != nil {
		return nil, err
	}
	return &SimulateResponseData{Simulation: target.Simulation, Auction: target.Auction}, nil
}

// doRecalibrateVenues 按当前的玩法平衡设置逐个重新推导并验算全部地图, 每个地图单独提交
//
// 启用的地图验算未通过时不保存, 保留原来的参数, 需要调整后再保存或先停用; 验算在写事务外进行, 提交时检查是否被并发修改。
func doRecalibrateVenues(ctx context.Context) (*RecalibrateResponseData, error) {
	var venues []venue.Venue
	if err := db.DB(ctx).Order("sort_order, id").Find(&venues).Error; err != nil {
		return nil, err
	}
	data := &RecalibrateResponseData{Results: make([]RecalibrateResult, 0, len(venues))}
	updated := false
	defer func() {
		if updated {
			cache.Invalidate(ctx, cache.NamespaceVenues)
		}
	}()
	for i := range venues {
		candidate := venues[i]
		err := venue.Validate(db.DB(ctx), &candidate)
		if err == nil {
			err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
				var locked venue.Venue
				if err := LockVenue(tx, &locked, venues[i].ID); err != nil {
					return err
				}
				if !locked.UpdatedAt.Equal(venues[i].UpdatedAt) {
					// 模拟期间地图被并发修改, 基于最新记录在事务内重算
					if err := venue.Validate(tx, &locked); err != nil {
						return err
					}
					candidate = locked
					return tx.Save(&candidate).Error
				}
				if err := venue.ValidateConfig(tx, &candidate); err != nil {
					return err
				}
				return tx.Save(&candidate).Error
			})
		}
		result := RecalibrateResult{ID: candidate.ID, Code: candidate.Code, Name: candidate.Name, Updated: err == nil}
		var invalid *venue.InvalidError
		switch {
		case err == nil:
			updated = true
		case errors.As(err, &invalid):
			result.Reason = err.Error()
		case err.Error() == venue.VenueNotFound:
			// 推导期间被删除
			continue
		default:
			return nil, err
		}
		data.Results = append(data.Results, result)
	}
	return data, nil
}

// LockVenue 锁定地图, 防止并发修改和删除互相覆盖
func LockVenue(tx *gorm.DB, target *venue.Venue, venueID uint64) error {
	return admin.LockByID(tx, target, venueID, venue.VenueNotFound)
}

// ApplyVenue 写入地图字段, 由 venue.Validate 校验
func ApplyVenue(target *venue.Venue, req *VenueRequest) {
	target.Code = req.Code
	target.Name = strings.TrimSpace(req.Name)
	target.Description = strings.TrimSpace(req.Description)
	target.ImageURL = req.ImageURL
	target.SortOrder = req.SortOrder
	target.IsEnabled = req.IsEnabled
	target.PveEnabled = req.PveEnabled
	target.RankedEnabled = req.RankedEnabled
	target.BidCurrency = req.BidCurrency
	target.EntryCost = req.EntryCost
	target.Requirements = req.Requirements
	target.Lots = req.Lots
	target.Auction = req.Auction
	target.Bots = req.Bots
	target.Pve = req.Pve
	target.Consumables = req.Consumables
	target.Host = req.Host
}

// venueFields 地图可修改的字段, 用于操作日志
func venueFields(target *venue.Venue) map[string]interface{} {
	return map[string]interface{}{
		"code":           target.Code,
		"name":           target.Name,
		"description":    target.Description,
		"image_url":      target.ImageURL,
		"sort_order":     target.SortOrder,
		"is_enabled":     target.IsEnabled,
		"pve_enabled":    target.PveEnabled,
		"ranked_enabled": target.RankedEnabled,
		"bid_currency":   target.BidCurrency,
		"entry_cost":     target.EntryCost,
		"requirements":   target.Requirements,
		"lots":           target.Lots,
		"auction":        target.Auction,
		"bots":           target.Bots,
		"pve":            target.Pve,
		"consumables":    target.Consumables,
		"host":           target.Host,
	}
}
