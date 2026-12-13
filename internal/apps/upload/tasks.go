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

package upload

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/storage"
	"github.com/NuoXianTech/blindcrate/internal/task"
	"github.com/hibiken/asynq"
	"gorm.io/gorm"
)

func init() {
	// 删除没有被引用的上传图片, 可以重复执行, 失败时重试几次; 未配置时不清理
	task.Register(task.Job{Type: task.TypeUploadCleanup, Handler: HandleCleanup, Cron: config.Config.Schedule.UploadCleanup, Periodic: true, Queue: task.QueueLow, MaxRetry: 3})
	RegisterPurpose(PurposeAvatar, false, true, 256)
	RegisterReference("users", "avatar_url")
	RegisterJSONReference("settings", "value")
}

// reference 登记的图片引用位置; isJSON 为 true 表示按整个 JSON 文本查找存储 key
type reference struct {
	table  string
	column string
	isJSON bool
}

// references 保存图片地址的位置, 见 RegisterReference 和 RegisterJSONReference; 只在启动前写入
//
// 已软删除的行也算引用, 恢复后图片仍可用; 设置组按整个 JSON 查找, 如站点 Logo。
var references []reference

// unreferencedURLCond 候选扫描中未被 URL 字段引用的条件, 在启动后第一次清理时生成
var unreferencedURLCond = sync.OnceValue(func() string {
	return buildUnreferencedURLCond(references)
})

// reverseRunes 返回字符串的倒序 rune 切片
func reverseRunes(s string) []rune {
	runes := []rune(s)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return runes
}

// reverseKeyRange 把按后缀匹配 key 转换成 REVERSE(col) COLLATE "C" 上的半开前缀区间 [lower, upper)
//
// 仅当 key 为空或首字符已达最大 Unicode 码点时返回 false, 调用方回退到 RIGHT 匹配。
func reverseKeyRange(key string) (lower, upper string, ok bool) {
	if key == "" {
		return "", "", false
	}
	runes := reverseRunes(key)
	lower = string(runes)

	last := runes[len(runes)-1]
	if last >= utf8.MaxRune {
		return "", "", false
	}
	next := last + 1

	// UTF-8 中不存在代理区码点, 跳过代理区保持字典序区间精确
	if next >= 0xD800 && next <= 0xDFFF {
		next = 0xE000
	}
	runes[len(runes)-1] = next
	return lower, string(runes), true
}

// reverseRangeNotExists 构造针对单张业务表 URL 列的 REVERSE(col) COLLATE "C" 区间 NOT EXISTS 条件
func reverseRangeNotExists(table, column, lowerExpr, upperExpr string) string {
	return fmt.Sprintf(
		"NOT EXISTS (SELECT 1 FROM %[1]s WHERE %[2]s <> '' AND REVERSE(%[2]s) COLLATE \"C\" >= %[3]s AND REVERSE(%[2]s) COLLATE \"C\" < %[4]s)",
		table, column, lowerExpr, upperExpr,
	)
}

// buildUnreferencedURLCond 构造候选分页中针对 URL 字段的未引用条件, 利用 REVERSE(col) COLLATE "C" 索引反查
func buildUnreferencedURLCond(refs []reference) string {
	conds := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.isJSON {
			continue
		}
		conds = append(conds, reverseRangeNotExists(
			ref.table,
			ref.column,
			"REVERSE(uploads.key)",
			"(LEFT(REVERSE(uploads.key), LENGTH(uploads.key) - 1) || CHR(ASCII(LEFT(uploads.key, 1)) + 1))",
		))
	}
	if len(conds) == 0 {
		return "TRUE"
	}
	return strings.Join(conds, " AND ")
}

// buildUnreferencedCond 构造加锁删除时的完整未引用复核条件(URL 索引范围 + JSON 文本)和绑定参数
func buildUnreferencedCond(refs []reference, key string) (string, []any) {
	lower, upper, hasRange := reverseKeyRange(key)
	conds := make([]string, 0, len(refs))
	args := make([]any, 0, len(refs)*2)
	for _, ref := range refs {
		if ref.isJSON {
			conds = append(conds, fmt.Sprintf("NOT EXISTS (SELECT 1 FROM %s WHERE STRPOS(%s::text, ?) > 0)", ref.table, ref.column))
			args = append(args, key)
			continue
		}
		if hasRange {
			conds = append(conds, reverseRangeNotExists(ref.table, ref.column, "?", "?"))
			args = append(args, lower, upper)
			continue
		}
		conds = append(conds, fmt.Sprintf("NOT EXISTS (SELECT 1 FROM %s WHERE RIGHT(%s, LENGTH(?)) = ?)", ref.table, ref.column))
		args = append(args, key, key)
	}
	if len(conds) == 0 {
		return "TRUE", nil
	}
	return strings.Join(conds, " AND "), args
}

// loadJSONReferenceTexts 一次性加载全部登记的 JSON 引用文本, 用于在候选阶段内存过滤, 避免每个上传重复扫描配置表
func loadJSONReferenceTexts(ctx context.Context) ([]string, error) {
	var texts []string
	for _, ref := range references {
		if !ref.isJSON {
			continue
		}
		var rows []string
		query := fmt.Sprintf("SELECT %s::text FROM %s", ref.column, ref.table)
		if err := db.DB(ctx).Raw(query).Scan(&rows).Error; err != nil {
			return nil, err
		}
		texts = append(texts, rows...)
	}
	return texts, nil
}

// isReferencedInJSON 判断 key 是否出现在预加载的 JSON 文本快照中
func isReferencedInJSON(key string, texts []string) bool {
	if key == "" {
		return false
	}
	for _, text := range texts {
		if strings.Contains(text, key) {
			return true
		}
	}
	return false
}

// HandleCleanup 删除上传后超过保留天数仍没有被引用的图片, 保留天数见 settings.UploadSettings
//
// 先软删除记录再删除文件, 与上传同一个文件时在咨询锁上排队; 删除文件失败时回滚, 下次重试。
// 可以重复执行, 中途失败时已删除的图片不会恢复。
func HandleCleanup(ctx context.Context, _ *asynq.Task) error {
	cfg, err := settings.Upload.Get(ctx)
	if err != nil {
		return err
	}
	store, err := storage.Default()
	if err != nil {
		return err
	}
	jsonTexts, err := loadJSONReferenceTexts(ctx)
	if err != nil {
		return err
	}
	cutoff := time.Now().AddDate(0, 0, -cfg.RetentionDays)
	var deleted int
	var lastID uint64
	for {
		var candidates []Upload
		if err := db.DB(ctx).Where("id > ? AND created_at < ? AND "+unreferencedURLCond(), lastID, cutoff).
			Order("id").Limit(cleanupBatch).Find(&candidates).Error; err != nil {
			return err
		}
		for _, candidate := range candidates {
			if isReferencedInJSON(candidate.Key, jsonTexts) {
				continue
			}
			ok, err := deleteUpload(ctx, store, &candidate, cutoff)
			if err != nil {
				return fmt.Errorf("delete upload %d: %w", candidate.ID, err)
			}
			if ok {
				deleted++
			}
		}
		if len(candidates) < cleanupBatch {
			break
		}
		lastID = candidates[len(candidates)-1].ID
	}
	if deleted > 0 {
		logger.InfoF(ctx, "[Upload] cleaned up %d unused uploads before %s", deleted, cutoff.Format(time.DateOnly))
	}
	return nil
}

// deleteUpload 加锁后再次确认仍未被引用且没有重新上传, 软删除记录并删除文件, 返回是否删除
func deleteUpload(ctx context.Context, store storage.Storage, upload *Upload, cutoff time.Time) (bool, error) {
	cond, condArgs := buildUnreferencedCond(references, upload.Key)
	args := make([]any, 0, 2+len(condArgs))
	args = append(args, upload.ID, cutoff)
	args = append(args, condArgs...)

	var deleted bool
	err := db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockKey(tx, upload.Key); err != nil {
			return err
		}
		result := tx.Where("id = ? AND created_at < ? AND "+cond, args...).Delete(&Upload{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		deleted = true
		return store.Delete(ctx, upload.Key)
	})
	return deleted, err
}
