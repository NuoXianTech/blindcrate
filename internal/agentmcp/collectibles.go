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

package agentmcp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
)

type collectionInput struct {
	AfterID uint64 `json:"after_id,omitempty" jsonschema:"下一页传上次返回的 next_after_id"`
	Limit   int    `json:"limit,omitempty" jsonschema:"每页 1 到 100 种，默认 50"`
}

type collectible struct {
	ItemID       uint64 `json:"item_id"`
	Name         string `json:"name"`
	Quality      int16  `json:"quality"`
	Quantity     int64  `json:"quantity"`
	SellCurrency string `json:"sell_currency"`
	SellPrice    int64  `json:"sell_price"`
	MaxSell      int64  `json:"max_sell" gorm:"-"`
}

type collection struct {
	Items       []collectible `json:"items"`
	NextAfterID uint64        `json:"next_after_id,omitempty"`
	KeepOne     bool          `json:"keep_one_collectible"`
	Version     int64         `json:"game_settings_version"`
	FeeRate     int32         `json:"fee_rate" jsonschema:"手续费率，单位为基点"`
}

func listCollectibles(ctx context.Context, c caller, in collectionInput) (collection, error) {
	if !c.token.Capabilities(c.cfg).SellCollectibles {
		return collection{}, fault.Forbidden(inventory.SaleDenied)
	}
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 100 || in.AfterID > 1<<63-1 {
		return collection{}, fault.Invalid(fault.InvalidParams)
	}
	tx := db.DB(ctx)
	prefs, err := playersettings.Read(tx, c.token.UserID)
	if err != nil {
		return collection{}, err
	}
	economy, err := settings.Economy.Load(tx)
	if err != nil {
		return collection{}, err
	}
	out := collection{KeepOne: prefs.KeepOneCollectible, Version: prefs.Version, FeeRate: int32(economy.SellFeeRate)}
	err = tx.Table("inventory_items i").Select("i.item_id,i.quantity,t.name,t.quality,t.sell_currency,t.sell_price").
		Joins("JOIN items t ON t.id=i.item_id AND t.deleted_at IS NULL").
		Where("i.user_id=? AND i.quantity>0 AND i.item_id>? AND t.category=?", c.token.UserID, in.AfterID, item.CategoryCollectible).
		Order("i.item_id").Limit(in.Limit + 1).Find(&out.Items).Error
	if err != nil {
		return collection{}, err
	}
	out.prepare(in.Limit)
	return out, nil
}

func (out *collection) prepare(limit int) {
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextAfterID = out.Items[limit-1].ItemID
	}
	for i := range out.Items {
		it := &out.Items[i]
		if it.SellPrice > 0 {
			it.MaxSell = it.Quantity
			if out.KeepOne {
				it.MaxSell--
			}
			it.MaxSell = min(it.MaxSell, inventory.MaxQuantity)
		}
	}
}

type saleInput struct {
	RequestID string                           `json:"request_id" jsonschema:"新出售使用唯一编号，重试沿用原值"`
	Items     []inventory.SellItemsRequestItem `json:"items" jsonschema:"1 到 100 种藏品，每项填写物品 ID、出售数量和查询到的原始售价与货币"`
	Version   int64                            `json:"game_settings_version" jsonschema:"list_collectibles 返回的设置版本"`
	FeeRate   int32                            `json:"fee_rate" jsonschema:"list_collectibles 返回的手续费率"`
}

type saleResult struct {
	Order    *inventory.SellOrderDetail `json:"order"`
	Replayed bool                       `json:"replayed"`
}

func sellCollectibles(ctx context.Context, c caller, in saleInput) (saleResult, error) {
	if !c.token.Capabilities(c.cfg).SellCollectibles {
		return saleResult{}, fault.Forbidden(inventory.SaleDenied)
	}
	if !requestPattern.MatchString(in.RequestID) {
		return saleResult{}, fault.Invalid(fault.InvalidParams)
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("mcp:sell", c.token.UserID), ratelimit.PerMinute(60)); !ok {
		return saleResult{}, fault.TooFrequent("出售过于频繁")
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("mcp:sell:%d:%s", c.token.ID, in.RequestID)))
	order, replayed, err := inventory.SellCollectibles(ctx, c.token.UserID, c.token.ID, &inventory.SellItemsRequest{
		Items: in.Items, GameSettingsVersion: &in.Version, FeeRate: &in.FeeRate, IdempotencyKey: fmt.Sprintf("%x", key),
	})
	return saleResult{Order: order, Replayed: replayed}, err
}

func saleAudit(in saleInput, out saleResult) map[string]string {
	fields := map[string]string{"item_kinds": strconv.Itoa(len(in.Items))}
	addIdentifier(fields, "request_id", in.RequestID)
	if out.Order != nil {
		fields["order_id"] = strconv.FormatUint(out.Order.ID, 10)
		fields["replayed"] = strconv.FormatBool(out.Replayed)
		fields["keep_one_collectible"] = strconv.FormatBool(out.Order.KeepOneCollectible)
		lines := make([]string, 0, len(out.Order.Items))
		var n int64
		for _, it := range out.Order.Items {
			n += it.Quantity
			lines = append(lines, fmt.Sprintf("#%d × %d", it.ItemID, it.Quantity))
		}
		fields["sold_items"] = strings.Join(lines, "、")
		fields["sold_quantity"] = strconv.FormatInt(n, 10)
		if !out.Replayed {
			var net, fees []reward.Line
			for _, income := range out.Order.Incomes {
				net = append(net, reward.Line{Currency: income.Currency, Amount: income.Amount - income.Fee})
				fees = append(fees, reward.Line{Currency: income.Currency, Amount: income.Fee})
			}
			fields["sale_net"] = assetSummary(net)
			fields["sale_fees"] = assetSummary(fees)
		}
	}
	return fields
}
