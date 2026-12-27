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
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/ledger"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ws"
)

func init() {
	match.RegisterProvider(venue.ModeAI, &provider{kind: venue.ModeAI})
	match.RegisterProvider(venue.ModePve, &provider{kind: venue.ModePve})
	match.RegisterProvider(venue.ModeRanked, &provider{kind: venue.ModeRanked})
	stats.RegisterMetric(MetricBidWon, "成交次数")
	reward.RegisterBizType(BizEntryFee, "对局入场费")
	reward.RegisterBizType(BizRefund, "对局退还")
	reward.RegisterBizType(BizReward, "竞拍所得")
	ledger.RegisterBizType(ledger.KindWallet, BizCarryFreeze, "冻结带入资金")
	ledger.RegisterBizType(ledger.KindWallet, BizCarryRelease, "解冻带入资金")
	ledger.RegisterBizType(ledger.KindWallet, BizBidSettle, "竞拍成交")
	ledger.RegisterBizType(ledger.KindWallet, BizPoolShare, "奖池分红")
	ws.Handle(MessageBid, handleBid)
	ws.Handle(MessageUse, handleUse)
	registerEffects()
	registerStrategies()
	venue.RegisterBalancer(balance)
}

// provider 按地图提供一种模式的玩法
type provider struct {
	kind string
}

// Mode 按玩法代码中的地图代码查找地图, 已删除的地图也返回, 进行中的对局还要用它打完
func (p *provider) Mode(ctx context.Context, code string) (match.Mode, error) {
	v, ok, err := venue.CachedByCode(db.DB(ctx), strings.TrimPrefix(code, p.kind+":"), true)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return &venueMode{kind: p.kind, venue: v}, nil
}

// venueMode 一张地图的一种模式, 每次查找玩法时按地图的当前配置创建
//
// 准入和开局使用地图的当前配置, 开局后只使用 Match.Venue 和 Lot 中的快照。
type venueMode struct {
	kind  string
	venue *venue.Venue
}

func (vm *venueMode) Code() string { return vm.kind + ":" + vm.venue.Code }

func (vm *venueMode) PlayerCount() int { return playerCount }

func (vm *venueMode) MinHumans() int {
	if vm.kind == venue.ModePve {
		return 1
	}
	if vm.kind == venue.ModeAI {
		return playerCount
	}
	return rankedMinHumans
}

func (vm *venueMode) MaxHumans() int {
	if vm.kind == venue.ModePve {
		return 1
	}
	return playerCount
}

func (vm *venueMode) BotFillAfter() time.Duration {
	if vm.kind == venue.ModePve {
		return 0
	}
	return rankedBotFillAfter
}
