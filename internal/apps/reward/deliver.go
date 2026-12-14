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

package reward

import (
	"context"
	"errors"

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// Failure 一份奖励因为内容本身而发不出的原因, 见 FailureOf
type Failure int

const (
	// Delivered 不是奖励内容的问题: 没有出错, 或者是余额不足、查库失败等其他错误
	Delivered Failure = iota
	// Unavailable 奖励中的货币已停用或不存在, 物品已下架或已删除, 或者折算后什么也发不出; 配置改好后可以再发
	Unavailable
	// TooLarge 合并同类项后超出单笔变动的上限
	TooLarge
)

// errNothing 折算后什么也发不出, 见 Prepare
var errNothing = errors.New("reward: nothing to deliver")

// ErrSkipItem BatchItem.BeforeDeliver 返回该错误时, 回滚保存点并静默跳过该项(如并发已领取), 不计入失败次数
var ErrSkipItem = errors.New("reward: skip batch item")

// FailureOf 判断 Apply、Prepare 或 Deliver 返回的错误是不是奖励内容的问题, 各模块按它换成自己的提示
func FailureOf(err error) Failure {
	if err == nil {
		return Delivered
	}
	if errors.Is(err, errNothing) {
		return Unavailable
	}
	switch err.Error() {
	case item.ItemNotFound, item.ItemDisabled, wallet.CurrencyNotFound, wallet.CurrencyDisabled:
		return Unavailable
	case wallet.AmountInvalid, inventory.QuantityInvalid:
		return TooLarge
	}
	return Delivered
}

// Map 将奖励内容失败的原因映射为调用方的业务错误; Delivered 返回 nil
func (f Failure) Map(unavailable, tooLarge error) error {
	switch f {
	case Unavailable:
		return unavailable
	case TooLarge:
		return tooLarge
	default:
		return nil
	}
}

// MapFailure 判断 err 是否为奖励内容不可发放错误, 是则映射为对应业务错误, 否则原样返回 err
func MapFailure(err, unavailable, tooLarge error) error {
	if mapped := FailureOf(err).Map(unavailable, tooLarge); mapped != nil {
		return mapped
	}
	return err
}

// Prepare 把配置中的一份奖励换成现在实际要发放的内容: 已下架或已删除的物品按回收价折成货币(见 Deliverable), 再合并同类项
//
// 全是已下架且没有回收价的物品时什么也发不出, 返回的错误 FailureOf 为 Unavailable; 合并后超出上限时为 TooLarge。
// 需要在发放前记下实际内容时调用, 否则直接用 Deliver。
func Prepare(tx *gorm.DB, bundle Bundle) (Bundle, error) {
	itemIDs := make([]uint64, len(bundle.Items))
	for i, line := range bundle.Items {
		itemIDs[i] = line.ItemID
	}
	items, err := item.Resolve(tx, itemIDs)
	if err != nil {
		return Bundle{}, err
	}
	return prepareWith(bundle, items)
}

// PrepareBatch 批量预处理多份奖励: 一次性查询全部涉及的物品, 再逐份折算下架物品并合并同类项
//
// 返回与 bundles 等长的预处理结果和逐份业务错误(可用 FailureOf 判断); 仅查库失败时返回第三个错误。
func PrepareBatch(tx *gorm.DB, bundles []Bundle) ([]Bundle, []error, error) {
	if len(bundles) == 0 {
		return nil, nil, nil
	}
	var itemIDs []uint64
	for _, b := range bundles {
		for _, line := range b.Items {
			itemIDs = append(itemIDs, line.ItemID)
		}
	}
	items, err := item.Resolve(tx, itemIDs)
	if err != nil {
		return nil, nil, err
	}
	prepared := make([]Bundle, len(bundles))
	itemErrs := make([]error, len(bundles))
	for i, b := range bundles {
		prepared[i], itemErrs[i] = prepareWith(b, items)
	}
	return prepared, itemErrs, nil
}

// prepareWith 按已查出的物品信息完成单份奖励的折算与归一化
func prepareWith(bundle Bundle, items map[uint64]*item.Item) (Bundle, error) {
	converted := deliverableWith(bundle, items, nil)
	normalized, err := converted.Normalize()
	if err != nil {
		return Bundle{}, err
	}
	if normalized.IsEmpty() {
		return Bundle{}, errNothing
	}
	return normalized, nil
}

// Delivery 一次发放的结果, 见 Deliver
type Delivery struct {
	Bundle   Bundle // 实际发放的内容, 已下架的物品已折成货币
	replayed bool
	result   *Result
}

// Deliver 发放一份配置好的奖励(任务、签到、邮件附件、兑换码等), req.Bundle 为配置中的内容, 发放前先经过 Prepare
//
// tx 必须是调用方开启的事务, 返回错误时调用方应回滚整个事务; 领取资格和防重复领取由调用方在同一个事务中保证,
// 幂等键只是兜底: 重试时已下架的物品会折成货币, 内容变了, 幂等键拦不住。
// 奖励发不出时返回的错误用 FailureOf 判断, 此时不应记为已领取, 配置改好后还可以再领。
// 事务提交后调用 Delivery.Push 推送给用户。
func Deliver(tx *gorm.DB, req *ApplyRequest) (*Delivery, error) {
	bundle, err := Prepare(tx, req.Bundle)
	if err != nil {
		return nil, err
	}
	prepared := *req
	prepared.Bundle = bundle
	return DeliverPrepared(tx, &prepared)
}

// DeliverPrepared 发放一份已经由 Prepare 或 PrepareBatch 处理过的奖励, 跳过重复的物品查询与折算
func DeliverPrepared(tx *gorm.DB, req *ApplyRequest) (*Delivery, error) {
	result, replayed, err := Apply(tx, req)
	if err != nil {
		return nil, err
	}
	return &Delivery{Bundle: result.Bundle, replayed: replayed, result: result}, nil
}

// Replayed 这次发放是否命中了之前的流水, 没有产生新的变动
func (d *Delivery) Replayed() bool { return d.replayed }

// Push 把变动后的余额和物品数量推送给用户, 需要在事务提交后调用; 重放时不推送, 推送失败只记录日志
func (d *Delivery) Push(ctx context.Context) {
	PushDeliveries(ctx, d)
}

// PushDeliveries 合并多次非重放发放产生的流水, 按余额和物品各自一次推送给对应用户, 需要在事务提交后调用
func PushDeliveries(ctx context.Context, deliveries ...*Delivery) {
	results := make([]*Result, 0, len(deliveries))
	for _, d := range deliveries {
		if d == nil || d.replayed {
			continue
		}
		results = append(results, d.result)
	}
	PushResults(ctx, results...)
}

// Received 实际发放的内容, 带名称便于展示
func (d *Delivery) Received(tx *gorm.DB) ([]Line, error) {
	lines, err := Lines(tx, d.Bundle)
	if err != nil {
		return nil, err
	}
	return lines[0], nil
}

// ReceivedLines 一次性查出多次发放的名称并合并同类货币和物品明细
func ReceivedLines(tx *gorm.DB, deliveries ...*Delivery) ([]Line, error) {
	bundles := make([]Bundle, 0, len(deliveries))
	for _, d := range deliveries {
		if d != nil {
			bundles = append(bundles, d.Bundle)
		}
	}
	if len(bundles) == 0 {
		return []Line{}, nil
	}
	grouped, err := Lines(tx, bundles...)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, lines := range grouped {
		total += len(lines)
	}
	all := make([]Line, 0, total)
	for _, lines := range grouped {
		all = append(all, lines...)
	}
	return MergeLines(all), nil
}

// BatchItem 批量发放中的一项, 见 DeliverBatch
type BatchItem struct {
	Request       ApplyRequest
	BeforeDeliver func(tx *gorm.DB) error // 可选, 在保存点内发放前执行(如写领取记录); 返回 ErrSkipItem 时回滚并跳过该项
}

// BatchDelivery 批量发放的结果, 见 DeliverBatch
type BatchDelivery struct {
	Claimed      []int       // 成功发放的项在入参 items 中的下标, 保持原顺序
	Deliveries   []*Delivery // 与 Claimed 一一对应的发放结果
	Skipped      int         // 因奖励内容不可发放(Unavailable / TooLarge)而跳过的项数
	FirstFailure Failure     // 第一项内容不可发放的原因, 未发生内容失败时为 Delivered
}

// Push 合并推送全部非重放的发放流水, 需要在事务提交后调用
func (b *BatchDelivery) Push(ctx context.Context) {
	if b == nil {
		return
	}
	PushDeliveries(ctx, b.Deliveries...)
}

// Received 一次性查出全部成功发放项的名称并合并同类货币与物品明细
func (b *BatchDelivery) Received(tx *gorm.DB) ([]Line, error) {
	if b == nil {
		return []Line{}, nil
	}
	return ReceivedLines(tx, b.Deliveries...)
}

// recordFailure 记录一次内容不可发放错误; 若为内容失败则累计 Skipped 并记录首个原因后返回 true
func (b *BatchDelivery) recordFailure(err error) bool {
	failure := FailureOf(err)
	if failure == Delivered {
		return false
	}
	b.Skipped++
	if b.FirstFailure == Delivered {
		b.FirstFailure = failure
	}
	return true
}

// DeliverBatch 在调用方事务内批量发放多份奖励
//
// 一次性预处理全部奖励(折算下架物品并归一化), 按统一顺序锁齐用户背包与余额行, 再逐项在及时释放的保存点内执行:
// - BeforeDeliver 返回 ErrSkipItem 时回滚保存点并静默跳过, 不计入 Skipped
// - 单项奖励内容不可发放(Unavailable / TooLarge)时回滚保存点、累计 Skipped 并记录首个 FirstFailure 后继续其余项
// - 发生其他错误(如查库失败、死锁)时立即中止并返回错误
func DeliverBatch(tx *gorm.DB, userID uint64, savePoint string, items []BatchItem) (*BatchDelivery, error) {
	batch := &BatchDelivery{}
	if len(items) == 0 {
		return batch, nil
	}

	rawBundles := make([]Bundle, len(items))
	for i := range items {
		rawBundles[i] = items[i].Request.Bundle
	}
	prepared, prepErrs, err := PrepareBatch(tx, rawBundles)
	if err != nil {
		return nil, err
	}

	type readyItem struct {
		index   int
		item    BatchItem
		request ApplyRequest
	}
	ready := make([]readyItem, 0, len(items))
	lockBundles := make([]Bundle, 0, len(items))
	for i := range items {
		if prepErrs[i] != nil {
			if batch.recordFailure(prepErrs[i]) {
				continue
			}
			return nil, prepErrs[i]
		}
		req := items[i].Request
		req.UserID = userID
		req.Bundle = prepared[i]
		ready = append(ready, readyItem{index: i, item: items[i], request: req})
		lockBundles = append(lockBundles, prepared[i])
	}
	if len(ready) == 0 {
		return batch, nil
	}

	// 一次按统一顺序锁齐全部涉及的背包和余额行, 避免循环发放时与并发操作死锁
	if err := Lock(tx, userID, lockBundles...); err != nil {
		return nil, err
	}

	batch.Claimed = make([]int, 0, len(ready))
	batch.Deliveries = make([]*Delivery, 0, len(ready))
	for i := range ready {
		entry := &ready[i]
		var delivery *Delivery
		spErr := db.WithSavePoint(tx, savePoint, func() error {
			if entry.item.BeforeDeliver != nil {
				if err := entry.item.BeforeDeliver(tx); err != nil {
					return err
				}
			}
			var err error
			delivery, err = DeliverPrepared(tx, &entry.request)
			return err
		})
		if spErr != nil {
			if errors.Is(spErr, ErrSkipItem) {
				continue
			}
			if batch.recordFailure(spErr) {
				continue
			}
			return nil, spErr
		}
		batch.Claimed = append(batch.Claimed, entry.index)
		batch.Deliveries = append(batch.Deliveries, delivery)
	}
	return batch, nil
}
