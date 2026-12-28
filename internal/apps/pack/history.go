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

package pack

import (
	"context"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

// QueryPackImports 获取导入记录列表, 不含每一项的结果
func QueryPackImports(ctx context.Context, req *ListPackImportsRequest) (int64, []Import, error) {
	offset := (req.Current - 1) * req.Size
	query := db.DB(ctx).Model(&Import{})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}
	imports := []Import{}
	if err := query.Omit("entries").Order("id DESC").Offset(offset).Limit(req.Size).Find(&imports).Error; err != nil {
		return 0, nil, err
	}
	return total, imports, nil
}

// queryPackImport 获取一条导入记录, 包括每一项的结果
func queryPackImport(ctx context.Context, importID uint64) (*Import, error) {
	var record Import
	if err := db.DB(ctx).Where("id = ?", importID).Limit(1).Find(&record).Error; err != nil {
		return nil, err
	}
	if record.ID == 0 {
		return nil, fault.NotFound(ImportNotFound)
	}
	return &record, nil
}
