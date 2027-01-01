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
	"maps"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"gorm.io/gorm"
)

func acceptsPractice(policy string, practice bool) bool {
	return policy == "" || policy == "practice_only" && practice || policy == "reward_only" && !practice
}

// AgentBudget 按开局日统计。账号同一时间只能有一局，准入时用整笔带入资金校验，
// 下一局只计上局成交价和未退还的入场费，不重复计算冻结、解冻。
func AgentBudget(tx *gorm.DB, t *agent.Token) (map[string]int64, error) {
	left := maps.Clone(t.Limits.DailySpend)
	if len(left) == 0 {
		return nil, nil
	}
	day := match.AgentDay()
	var rows []struct {
		Currency  string
		Spent     int64
		EntryCost reward.Bundle `gorm:"serializer:json"`
	}
	err := tx.Table("match_players mp").
		Select("am.venue->>'bid_currency' AS currency, ap.spent, ap.entry_cost").
		Joins("JOIN auction_players ap ON ap.match_id=mp.match_id AND ap.user_id=mp.user_id").
		Joins("JOIN auction_matches am ON am.match_id=mp.match_id").
		Where("mp.user_id=? AND mp.agent_token_id=? AND mp.created_at>=? AND NOT ap.is_practice", t.UserID, t.ID, day).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		left[row.Currency] = max(0, left[row.Currency]-row.Spent)
		for _, line := range row.EntryCost.Currencies {
			left[line.Currency] = max(0, left[line.Currency]-line.Amount)
		}
	}
	// 商店按实付总价占用购买当天的预算，已退款订单不计入。
	var orders []struct {
		Price reward.Bundle `gorm:"serializer:json"`
	}
	if err := tx.Table("shop_orders").Select("price").Where("agent_token_id=? AND user_id=? AND created_at>=? AND status=?", t.ID, t.UserID, day, "paid").Find(&orders).Error; err != nil {
		return nil, err
	}
	for _, order := range orders {
		for _, line := range order.Price.Currencies {
			left[line.Currency] = max(0, left[line.Currency]-line.Amount)
		}
	}
	return left, nil
}

func BudgetReason(l agent.Limits, left map[string]int64, currency string, carry int64, cost reward.Bundle) string {
	if l.MaxCarry > 0 && carry > l.MaxCarry {
		return "超出密钥单局带入上限"
	}
	if len(l.DailySpend) == 0 {
		return ""
	}
	remaining := maps.Clone(left)
	if carry > remaining[currency] {
		return "超出密钥每日支出上限"
	}
	remaining[currency] -= carry
	for _, line := range cost.Currencies {
		if line.Amount > remaining[line.Currency] {
			return "超出密钥每日支出上限"
		}
		remaining[line.Currency] -= line.Amount
	}
	return ""
}
