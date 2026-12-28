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
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// UseRequest 使用道具
type UseRequest struct {
	AgentTokenID  uint64         `json:"-"`
	SharedControl bool           `json:"shared_control"`
	MatchID       match.PublicID `json:"match_id" swaggertype:"string"`
	Round         int32          `json:"round"`   // 使用时的轮次, 与当前轮次不一致时拒绝
	ItemID        uint64         `json:"item_id"` // 效果属于对局场景的物品
}

// UseItem 真人在出价阶段对当前拍品使用一个道具: 扣除一个, 按效果算出情报并保存, 返回使用后自己的视角; 不影响出价和本轮的判定
//
// 本轮已出过价也可以用, 情报留到这个拍品之后几轮; 次数上限按整个仓库计。不满足使用规则时返回 *bidError, 原因可以直接展示。
func UseItem(ctx context.Context, userID uint64, req *UseRequest) (*AuctionView, error) {
	var matchItems []DepotItem
	_, err := match.AdvanceForPlayer(ctx, userID, req.MatchID, func(tx *gorm.DB, m *match.Match, players []match.Player) (*match.Phase, error) {
		if err := checkControl(tx, m, players, userID, req.AgentTokenID, req.SharedControl, req.ItemID); err != nil {
			return nil, err
		}
		st, seat, err := loadBiddingState(tx, m, players, userID, req.Round)
		if err != nil {
			return nil, err
		}

		p := st.player(seat)
		a := &st.auction
		rule := &a.Venue.Consumables
		limit := rule.MaxPerMatch(st.kind())
		switch {
		case p.IsPractice:
			return nil, rejectBid(UsePractice)
		case !st.lot.CanBid(seat):
			return nil, rejectBid(NotContender)
		case limit == 0:
			return nil, rejectBid(UseDisabled)
		case !rule.Allows(req.ItemID):
			return nil, rejectBid(UseNotAllowed)
		}
		target, ok, err := item.CachedByID(tx, req.ItemID)
		if err != nil {
			return nil, err
		}
		if !ok || effect.SceneOf(target.Effect) != effect.SceneMatch {
			return nil, rejectBid(UseUnusable)
		}
		var uses []Use
		if err := tx.Where("match_id = ? AND seat = ?", m.ID, seat).Order("id").Find(&uses).Error; err != nil {
			return nil, err
		}
		if int32(len(uses)) >= limit {
			return nil, rejectBid(UseLimitReached, limit)
		}
		for _, use := range uses {
			if use.ItemID == req.ItemID && use.Round == m.Round {
				return nil, rejectBid(UseRepeated)
			}
		}

		result, replayed, err := effect.Consume(tx, &effect.UseRequest{
			UserID:         userID,
			ItemID:         req.ItemID,
			BizID:          m.PublicID.String(),
			IdempotencyKey: fmt.Sprintf("%s:%d", matchKey(m.ID, "use", userID), len(uses)+1),
			Remark:         remarkOf(a.Venue.Name, st.kind()),
			Scopes:         stats.MatchScopes(a.Venue.Code, st.kind()),
		})
		if err != nil {
			if err.Error() == inventory.InsufficientQuantity {
				return nil, rejectBid(UseQuantityShort)
			}
			return nil, err
		}
		pushResult(tx, result, replayed)

		items, err := loadItems(tx, m.ID, 0)
		if err != nil {
			return nil, err
		}
		matchItems = items
		scene := &useScene{
			Lot:      st.lot,
			Rule:     st.rule(),
			Currency: a.Venue.BidCurrency,
			Round:    m.Round,
			Items:    lotItems(items, st.lot.LotNo),
			Uses:     uses,
		}
		if int(st.lot.LotNo) < len(st.lots) {
			scene.Next = &st.lots[st.lot.LotNo]
			scene.NextItems = lotItems(items, scene.Next.LotNo)
		}
		if a.Host != "" {
			if scene.Hints, err = loadHints(tx, m.ID, st.lot.LotNo); err != nil {
				return nil, err
			}
		}
		intel, err := effect.Apply[*UseContext, Intel](effect.SceneMatch, target.Effect, newUseContext(scene, rand.Int64N), target.EffectParams)
		if err != nil {
			// 现在用不了的道具不扣除: 返回错误时整个事务回滚
			var unusable *effect.UseError
			if errors.As(err, &unusable) {
				return nil, &bidError{reason: unusable.Reason}
			}
			return nil, err
		}
		return nil, tx.Create(&Use{
			MatchID: m.ID,
			LotNo:   st.lot.LotNo,
			Seat:    seat,
			ItemID:  target.ID,
			Round:   m.Round,
			Name:    target.Name,
			Effect:  target.Effect,
			Params:  target.EffectParams,
			Result:  intel,
		}).Error
	})
	if err != nil {
		return nil, wrapBidAdvanceErr(err)
	}
	view, err := queryAuctionWithItems(ctx, userID, req.MatchID, matchItems)
	return syncAgentView(ctx, userID, req.AgentTokenID, view, err)
}

// loadUses 一局中用掉的全部道具, 按使用顺序
func loadUses(tx *gorm.DB, matchID uint64) ([]Use, error) {
	var uses []Use
	if err := tx.Where("match_id = ?", matchID).Order("id").Find(&uses).Error; err != nil {
		return nil, err
	}
	return uses, nil
}

// UsableItem 背包中这局可以用的一种道具
type UsableItem struct {
	ItemID      uint64 `json:"item_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Quality     int16  `json:"quality"`
	ImageURL    string `json:"image_url"`
	Effect      string `json:"effect"`
	Quantity    int64  `json:"quantity"`
}

// QueryUsableItems 用户背包中这局可以用的道具: 效果属于对局场景且地图的道具规则允许, 按品质从高到低
//
// 只看地图规则和背包, 不检查阶段、次数和练习局; 这个模式不能用道具时为空。
// 对局不存在、不是暗拍或用户不是该局的真人玩家时返回 match.MatchNotFound。
func QueryUsableItems(ctx context.Context, userID uint64, matchID match.PublicID) ([]UsableItem, error) {
	tx := db.DB(ctx)
	var m match.Match
	if err := m.ForPlayer(tx, userID, matchID); err != nil {
		return nil, err
	}
	var a Match
	if err := tx.Where("match_id = ?", m.ID).Limit(1).Find(&a).Error; err != nil {
		return nil, err
	}
	var joined int64
	if err := tx.Model(&Player{}).Where("match_id = ? AND user_id = ?", m.ID, userID).Count(&joined).Error; err != nil {
		return nil, err
	}
	if a.MatchID == 0 || joined == 0 {
		return nil, fault.NotFound(match.MatchNotFound)
	}

	usable := []UsableItem{}
	kind, _, _ := strings.Cut(m.Mode, ":")
	rule := &a.Venue.Consumables
	if rule.MaxPerMatch(kind) == 0 {
		return usable, nil
	}
	var rows []UsableItem
	if err := tx.Model(&inventory.UserItem{}).
		Select("items.id AS item_id, items.name, items.description, items.quality, items.image_url, items.effect, inventory_items.quantity").
		Joins("JOIN items ON items.id = inventory_items.item_id AND items.deleted_at IS NULL").
		Where("inventory_items.user_id = ? AND inventory_items.quantity > 0 AND items.effect <> ''", userID).
		Order("items.quality DESC, items.id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if effect.SceneOf(row.Effect) == effect.SceneMatch && rule.Allows(row.ItemID) {
			usable = append(usable, row)
		}
	}
	return usable, nil
}
