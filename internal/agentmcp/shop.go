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
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop"
	"github.com/NuoXianTech/blindcrate/internal/captcha"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"gorm.io/gorm"
)

const manualShop = "商店购买需要人机验证，请玩家在游戏内购买"
const shopDenied = "未授权商店购买"

type product struct {
	Code        string                `json:"code"`
	Name        string                `json:"name"`
	Version     string                `json:"version"`
	Tab         string                `json:"tab"`
	Goods       []reward.Line         `json:"goods"`
	UnitPrice   []reward.CurrencyLine `json:"unit_price"`
	Eligible    bool                  `json:"eligible"`
	Limits      []shop.LimitView      `json:"limits"`
	Stock       *int64                `json:"stock,omitempty"`
	MaxQuantity int64                 `json:"max_quantity"`
	EndsAt      *time.Time            `json:"ends_at,omitempty"`
}

type catalog struct {
	PurchaseBlocked *failure         `json:"purchase_blocked,omitempty" jsonschema:"智能体当前无法购买的原因，商品数量仍按库存、限购、余额和预算计算"`
	Products        []product        `json:"products"`
	Budget          map[string]int64 `json:"budget_left,omitempty"`
}

func shopProduct(it shop.ItemView, left map[string]int64) (product, bool) {
	p := product{Code: it.Code, Name: it.Name, Tab: it.Tab, Version: it.UpdatedAt.UTC().Format(time.RFC3339Nano), Goods: it.Goods, UnitPrice: []reward.CurrencyLine{}, Eligible: it.Eligible, Limits: it.Limits, Stock: it.Stock, MaxQuantity: it.MaxQuantity, EndsAt: it.EndsAt}
	for _, line := range it.Price {
		if line.ItemID != 0 || line.Currency == "" || line.Amount <= 0 {
			return product{}, false
		}
		p.UnitPrice = append(p.UnitPrice, reward.CurrencyLine{Currency: line.Currency, Amount: line.Amount})
		if left != nil {
			p.MaxQuantity = min(p.MaxQuantity, left[line.Currency]/line.Amount)
		}
	}
	return p, true
}

func listShop(ctx context.Context, c caller, _ struct{}) (catalog, error) {
	if !c.token.Capabilities(c.cfg).BuyShop {
		return catalog{}, fault.Forbidden(shopDenied)
	}
	items, err := shop.QueryItems(ctx, c.token.UserID)
	if err != nil {
		return catalog{}, err
	}
	tx := db.DB(ctx)
	left, err := auction.AgentBudget(tx, c.token)
	if err != nil {
		return catalog{}, err
	}
	out := catalog{Products: []product{}, Budget: left}
	if err := match.CheckAgentPurchase(tx, c.token.UserID); err != nil {
		if fault.KindOf(err) != fault.KindConflict {
			return catalog{}, err
		}
		out.PurchaseBlocked = blockedBy(err)
	} else {
		policy, err := settings.Captcha.Load(tx)
		if err != nil {
			return catalog{}, err
		}
		if captcha.RequiresHuman(policy, captcha.SceneShop) {
			out.PurchaseBlocked = blockedBy(fault.Forbidden(manualShop))
		}
	}
	for _, it := range items {
		if p, ok := shopProduct(it, left); ok {
			out.Products = append(out.Products, p)
		}
	}
	return out, nil
}

type buyInput struct {
	RequestID string                `json:"request_id" jsonschema:"每笔新购买使用唯一编号，重试沿用原值"`
	Code      string                `json:"code"`
	Quantity  int64                 `json:"quantity" jsonschema:"购买份数，1 到 99"`
	Version   string                `json:"version" jsonschema:"原样传入 list_shop 返回的商品版本"`
	UnitPrice []reward.CurrencyLine `json:"unit_price" jsonschema:"原样传入每份价格，免费传空数组"`
}

type purchaseResult struct {
	Order    *shop.OrderView `json:"order"`
	Replayed bool            `json:"replayed"`
}

func (in buyInput) request(c caller) (*shop.PurchaseRequest, error) {
	if !c.token.Capabilities(c.cfg).BuyShop {
		return nil, fault.Forbidden(shopDenied)
	}
	if !requestPattern.MatchString(in.RequestID) || !shop.ValidCode(in.Code) || in.UnitPrice == nil || len(in.UnitPrice) > 8 {
		return nil, fault.Invalid(fault.InvalidParams)
	}
	if _, err := time.Parse(time.RFC3339Nano, in.Version); err != nil {
		return nil, fault.Invalid("请传入商品版本")
	}
	if in.Quantity < 1 || in.Quantity > shop.MaxQuantity {
		return nil, fault.Invalid(shop.QuantityInvalid)
	}
	seen := map[string]bool{}
	for _, line := range in.UnitPrice {
		if line.Amount <= 0 || line.Currency == "" || seen[line.Currency] {
			return nil, fault.Invalid(shop.AmountInvalid)
		}
		seen[line.Currency] = true
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("mcp:shop:%d:%s", c.token.ID, in.RequestID)))
	return &shop.PurchaseRequest{AgentTokenID: c.token.ID, Code: in.Code, Quantity: in.Quantity, Price: &reward.Bundle{Currencies: in.UnitPrice}, Version: in.Version, IdempotencyKey: fmt.Sprintf("%x", key), Guard: c.guardPurchase}, nil
}

func (c caller) guardPurchase(tx *gorm.DB, order *shop.Order, replay bool) error {
	if !replay {
		if err := match.LockAgentPurchase(tx, c.token.UserID); err != nil {
			return err
		}
	}
	token, err := agent.Active(tx, c.token.ID, c.token.UserID)
	if err != nil {
		return err
	}
	cfg, err := settings.Agent.Load(tx)
	if err != nil {
		return err
	}
	if !token.Capabilities(cfg).BuyShop {
		return fault.Forbidden(shopDenied)
	}
	if replay {
		return nil
	}
	policy, err := settings.Captcha.Load(tx)
	if err != nil {
		return err
	}
	if captcha.RequiresHuman(policy, captcha.SceneShop) {
		return fault.Forbidden(manualShop)
	}
	left, err := auction.AgentBudget(tx, token)
	if err != nil {
		return err
	}
	return checkShopCost(order.Price, left)
}

func checkShopCost(price reward.Bundle, left map[string]int64) error {
	if len(price.Items) > 0 {
		return fault.Forbidden("智能体购买不能消耗背包物品")
	}
	for _, line := range price.Currencies {
		if line.Amount <= 0 || left != nil && line.Amount > left[line.Currency] {
			return fault.Forbidden("超出密钥每日支出上限")
		}
	}
	return nil
}

func buyShop(ctx context.Context, c caller, in buyInput) (purchaseResult, error) {
	req, err := in.request(c)
	if err != nil {
		return purchaseResult{}, err
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("shop:buy", c.token.UserID), ratelimit.PerMinute(60)); !ok {
		return purchaseResult{}, fault.TooFrequent("购买过于频繁")
	}
	order, replayed, err := shop.Purchase(ctx, c.token.UserID, req)
	return purchaseResult{Order: order, Replayed: replayed}, err
}

func purchaseAudit(in buyInput, out purchaseResult) map[string]string {
	fields := map[string]string{"quantity": strconv.FormatInt(in.Quantity, 10)}
	addIdentifier(fields, "request_id", in.RequestID)
	if shop.ValidCode(in.Code) {
		addIdentifier(fields, "product_code", in.Code)
	}
	if out.Order != nil {
		fields["order_id"] = strconv.FormatUint(out.Order.ID, 10)
		fields["replayed"] = strconv.FormatBool(out.Replayed)
		fields["order_status"] = out.Order.Status
		if !out.Replayed {
			fields["paid"] = assetSummary(out.Order.Price)
			if len(out.Order.Price) == 0 {
				fields["paid"] = "0"
			}
			fields["goods_received"] = assetSummary(out.Order.Goods)
		}
	}
	return fields
}
