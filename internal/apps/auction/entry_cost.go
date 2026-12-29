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
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"gorm.io/gorm"
)

// EntryCheck 正式局入场所需的资产缺口。
type EntryCheck struct {
	Funded  bool // 出价货币足够支付入场费并冻结带入资金
	Missing []venue.CostLine
}

// CheckEntryCost 只读查询本局涉及的余额和物品。entry 来自地图的入场明细，同类项已合并。
func CheckEntryCost(tx *gorm.DB, userID uint64, currency string, carry int64, entry []venue.CostLine) (EntryCheck, error) {
	currencies := []string{currency}
	var ids []uint64
	for _, line := range entry {
		if line.Currency == "" {
			ids = append(ids, line.ItemID)
		} else if line.Currency != currency {
			currencies = append(currencies, line.Currency)
		}
	}
	var balances []wallet.Balance
	if err := tx.Select("currency", "balance").Where("user_id = ? AND currency IN ?", userID, currencies).Find(&balances).Error; err != nil {
		return EntryCheck{}, err
	}
	funds := make(map[string]int64, len(balances))
	for _, row := range balances {
		funds[row.Currency] = row.Balance
	}
	items := make(map[uint64]int64, len(ids))
	if len(ids) > 0 {
		var rows []inventory.UserItem
		if err := tx.Select("item_id", "quantity").Where("user_id = ? AND item_id IN ?", userID, ids).Find(&rows).Error; err != nil {
			return EntryCheck{}, err
		}
		for _, row := range rows {
			items[row.ItemID] = row.Quantity
		}
	}
	return entryShortfall(entry, currency, carry, funds, items), nil
}

func entryShortfall(entry []venue.CostLine, currency string, carry int64, funds map[string]int64, items map[uint64]int64) EntryCheck {
	check := EntryCheck{Funded: true}
	for _, line := range entry {
		if line.Currency == currency {
			line.Amount += carry
			carry = 0
		}
		if line.Currency != "" {
			line.Amount -= funds[line.Currency]
		} else {
			line.Amount -= items[line.ItemID]
		}
		if line.Amount > 0 {
			check.Missing = append(check.Missing, line)
			if line.Currency == currency {
				check.Funded = false
			}
		}
	}
	// 免入场费时明细里没有出价货币，仍需冻结带入资金。
	if carry > funds[currency] {
		check.Funded = false
		check.Missing = append(check.Missing, venue.CostLine{Currency: currency, Amount: carry - funds[currency]})
	}
	return check
}
