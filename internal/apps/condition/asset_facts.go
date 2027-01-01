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

package condition

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

type currencyParams struct {
	Currency string `json:"currency" label:"货币" binding:"required,max=32" input:"currency"`
}

func (p *currencyParams) Validate(tx *gorm.DB) (string, error) {
	var c wallet.Currency
	err := c.Exact(tx, p.Currency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return wallet.CurrencyNotFound, nil
	}
	return "", err
}

type itemParams struct {
	ItemID uint64 `json:"item_id" label:"物品" binding:"required,max=9223372036854775807" input:"item"`
}

func (p *itemParams) Validate(tx *gorm.DB) (string, error) {
	var it item.Item
	err := it.Exact(tx, p.ItemID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return item.ItemNotFound, nil
	}
	return "", err
}

func balances(req engine.Request, codes []string) (map[string]int64, error) {
	var rows []wallet.Balance
	if err := req.Tx.Select("currency", "balance").Where("user_id = ? AND currency IN ?", req.UserID, codes).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[string]int64, len(codes))
	for _, code := range codes {
		result[code] = 0
	}
	for _, row := range rows {
		result[row.Currency] = row.Balance
	}
	return result, nil
}

// 背包记录保留获得历史。数量用完时仍满足“收集过”，没有记录时两者都为零值。
type ownedItem struct {
	quantity  int64
	collected bool
}

func inventorySnapshot(req engine.Request, keys []string) (map[string]ownedItem, error) {
	ids := make([]uint64, len(keys))
	result := make(map[string]ownedItem, len(keys))
	for i, k := range keys {
		id, err := strconv.ParseUint(k, 10, 63)
		if err != nil {
			return nil, err
		}
		ids[i] = id
		result[k] = ownedItem{}
	}
	var rows []inventory.UserItem
	if err := req.Tx.Select("item_id", "quantity").Where("user_id = ? AND item_id IN ?", req.UserID, ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[strconv.FormatUint(row.ItemID, 10)] = ownedItem{quantity: row.Quantity, collected: true}
	}
	return result, nil
}

func init() {
	engine.RegisterProvider(&Providers, "wallet", balances)
	RegisterLookup(engine.Fact[currencyParams, int64]{
		Key: "wallet.available", Label: "可用余额", Category: "资产", Kind: engine.Money,
		Description: "不含冻结金额，金额按币种最小单位配置",
		Describe:    func(p currencyParams) string { return p.Currency + " 可用余额（最小单位）" },
	}, func(p currencyParams) engine.Dependency { return engine.Dependency{Source: "wallet", Key: p.Currency} })

	engine.RegisterProvider(&Providers, "inventory", inventorySnapshot)
	dep := func(p itemParams) engine.Dependency {
		return engine.Dependency{Source: "inventory", Key: strconv.FormatUint(p.ItemID, 10)}
	}
	collect := func(p itemParams) []engine.Dependency { return []engine.Dependency{dep(p)} }
	engine.Register(&Facts, engine.Fact[itemParams, int64]{
		Key: "inventory.quantity", Label: "持有物品数量", Category: "资产", Kind: engine.Integer, Collect: collect,
		Resolve: func(r engine.Reader, p itemParams) (int64, error) {
			v, err := engine.Read[ownedItem](r, dep(p))
			return v.quantity, err
		},
		Describe: func(p itemParams) string { return fmt.Sprintf("物品 #%d 持有数量", p.ItemID) },
	})
	engine.Register(&Facts, engine.Fact[itemParams, bool]{
		Key: "codex.collected", Label: "收集过物品", Category: "图鉴", Kind: engine.Boolean, Collect: collect,
		Resolve: func(r engine.Reader, p itemParams) (bool, error) {
			v, err := engine.Read[ownedItem](r, dep(p))
			return v.collected, err
		},
		Describe: func(p itemParams) string { return fmt.Sprintf("收集过物品 #%d", p.ItemID) },
	})
}
