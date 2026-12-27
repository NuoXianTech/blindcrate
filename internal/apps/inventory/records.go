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

package inventory

import (
	"context"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// Record 用户自己看到的一条背包记录, 同一次变动的多种物品合并为一条, 不含操作人和幂等键
type Record struct {
	ID        uint64       `json:"id"` // 这次变动第一行流水的 ID
	BizType   string       `json:"biz_type"`
	BizID     string       `json:"biz_id"`
	Remark    string       `json:"remark"`
	CreatedAt time.Time    `json:"created_at"`
	Items     []RecordLine `json:"items"` // 每种物品一行, 按流水 ID 排序
}

// RecordLine 背包记录中一种物品的变动
type RecordLine struct {
	ItemID        uint64 `json:"item_id"`
	ItemName      string `json:"item_name"` // 变动时的物品名称
	Quantity      int64  `json:"quantity"`  // 正数获得, 负数消耗
	QuantityAfter int64  `json:"quantity_after"`
}

// batchKey 流水所属的批次, 即这次变动第一行流水的 ID, 与 Transaction.batch 一致
const batchKey = "CASE WHEN batch_id = 0 THEN id ELSE batch_id END"

// batch 流水所属的批次, 即这次变动第一行流水的 ID
func (t *Transaction) batch() uint64 {
	if t.BatchID == 0 {
		return t.ID
	}
	return t.BatchID
}

// canQueryBatchRoots 判断背包记录查询是否可以直接按根行 (batch_id = 0) 计数和分页
//
// 同批次流水共享 user_id 和 biz_type, 但明细物品和逐条 autoCreateTime 可能不同,
// 因此仅在未按物品或时间筛选时走根行快路径。
func canQueryBatchRoots(req *ListTransactionsRequest) bool {
	return req.ItemID == nil && req.StartTime == nil && req.EndTime == nil
}

// batchPageRow 带窗口总数的批次分页扫描结构
type batchPageRow struct {
	Batch      uint64
	TotalCount int64
}

// extractBatchPage 从带窗口总数的批次分页结果中拆出总数与批次 ID 列表
func extractBatchPage(page []batchPageRow) (int64, []uint64) {
	if len(page) == 0 {
		return 0, nil
	}
	batches := make([]uint64, len(page))
	for i, row := range page {
		batches[i] = row.Batch
	}
	return page[0].TotalCount, batches
}

// queryUserRecordBatches 分页获取用户的背包记录批次 ID 和总批次数
//
// 无物品/时间筛选时直查根行(batch_id = 0)命中部分索引, 有筛选时按批次表达式分组; 两条路径均用窗口函数一次扫描返回总数。
func queryUserRecordBatches(filtered func() *gorm.DB, req *ListTransactionsRequest) (int64, []uint64, error) {
	offset := (req.Current - 1) * req.Size
	roots := canQueryBatchRoots(req)

	var page []batchPageRow
	var err error
	if roots {
		err = filtered().Where("batch_id = 0").
			Select("id AS batch, COUNT(*) OVER() AS total_count").
			Order("id DESC").Offset(offset).Limit(req.Size).
			Scan(&page).Error
	} else {
		err = filtered().
			Select(batchKey + " AS batch, COUNT(*) OVER() AS total_count").
			Group(batchKey).Order("batch DESC").
			Offset(offset).Limit(req.Size).
			Scan(&page).Error
	}
	if err != nil {
		return 0, nil, err
	}
	if len(page) > 0 {
		total, batches := extractBatchPage(page)
		return total, batches, nil
	}
	if offset == 0 {
		return 0, nil, nil
	}

	// 页码越界时窗口查询返回空行, 仅在此兜底补查一次总数
	var total int64
	if roots {
		err = filtered().Where("batch_id = 0").Count(&total).Error
	} else {
		err = filtered().Select("COUNT(DISTINCT " + batchKey + ")").Scan(&total).Error
	}
	if err != nil {
		return 0, nil, err
	}
	return total, nil, nil
}

// QueryUserRecords 获取用户自己的背包记录, 同一次变动的多种物品合并为一条, 按时间倒序
//
// 先按批次分页, 再取出这一页各批次的流水; 按物品筛选时每条记录只含这种物品。
func QueryUserRecords(ctx context.Context, userID uint64, req *ListTransactionsRequest) (int64, []Record, error) {
	tx := db.DB(ctx)
	filtered := func() *gorm.DB {
		query := tx.Model(&Transaction{}).Where("user_id = ?", userID)
		if req.ItemID != nil {
			query = query.Where("item_id = ?", *req.ItemID)
		}
		if req.BizType != "" {
			query = query.Where("biz_type = ?", req.BizType)
		}
		if req.StartTime != nil {
			query = query.Where("created_at >= ?", *req.StartTime)
		}
		if req.EndTime != nil {
			query = query.Where("created_at < ?", *req.EndTime)
		}
		return query
	}

	total, batches, err := queryUserRecordBatches(filtered, req)
	if err != nil {
		return 0, nil, err
	}
	if len(batches) == 0 {
		return total, []Record{}, nil
	}

	var rows []Transaction
	if err := filtered().Where(batchKey+" IN ?", batches).Order("id").Find(&rows).Error; err != nil {
		return 0, nil, err
	}
	return total, groupRecords(batches, rows), nil
}

// groupRecords 把流水按批次合并成记录, 按 batches 的顺序返回
//
// rows 需按 ID 升序; 记录的时间、业务类型和备注取批次中最早的一行。
func groupRecords(batches []uint64, rows []Transaction) []Record {
	records := make([]Record, len(batches))
	index := make(map[uint64]int, len(batches))
	for i, batch := range batches {
		records[i] = Record{ID: batch, Items: []RecordLine{}}
		index[batch] = i
	}
	for _, row := range rows {
		i, ok := index[row.batch()]
		if !ok {
			continue
		}
		record := &records[i]
		if len(record.Items) == 0 {
			record.BizType, record.BizID, record.Remark, record.CreatedAt = row.BizType, row.BizID, row.Remark, row.CreatedAt
		}
		record.Items = append(record.Items, RecordLine{
			ItemID:        row.ItemID,
			ItemName:      row.ItemName,
			Quantity:      row.Quantity,
			QuantityAfter: row.QuantityAfter,
		})
	}
	return records
}
