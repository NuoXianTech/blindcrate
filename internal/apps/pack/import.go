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
	"errors"
	"fmt"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"gorm.io/gorm"
)

// entries 按依赖顺序列出包中的每一项, 同一种配置的代码重复时返回 PackKeyDuplicate
func (r *Run) entries() ([]*Entry, error) {
	var entries []*Entry
	for _, section := range r.pack.manifest.Sections {
		for _, e := range r.pack.contents[section].Entries(r) {
			e.section = section
			entries = append(entries, e)
		}
	}

	seen := map[string]struct{}{}
	for _, e := range entries {
		id := e.section + ":" + e.Key
		if _, ok := seen[id]; ok {
			return nil, packErrorf(PackKeyDuplicate, sectionLabel(e.section), e.Key)
		}
		seen[id] = struct{}{}
	}
	return entries, nil
}

// chooseActions 按提交的处理方式改名, 包中引用它的配置一起改为新代码; 返回每一项的处理方式, 没有对应项的处理方式忽略
func (r *Run) chooseActions(entries []*Entry, actions []PackAction) (map[*Entry]PackAction, error) {
	byID := map[string]*Entry{}
	for _, e := range entries {
		byID[e.section+":"+e.Key] = e
	}
	chosen := map[*Entry]PackAction{}
	for _, action := range actions {
		switch action.Action {
		case PackActionOverwrite, PackActionSkip, PackActionRename:
		default:
			return nil, packErrorf(PackActionInvalid)
		}
		if e := byID[action.Section+":"+action.Key]; e != nil {
			chosen[e] = action
		}
	}

	// 新代码不能与同种配置在包中的代码或其他新代码相同, 这样改名时引用不会串到别的配置上
	codes := map[string]struct{}{}
	for _, e := range entries {
		codes[e.section+":"+e.Key] = struct{}{}
	}
	for _, e := range entries {
		action, ok := chosen[e]
		if !ok || action.Action != PackActionRename {
			continue
		}
		if e.Rename == nil || !sectionOf(e.section).Renamable {
			return nil, packErrorf(PackRenameNotAllowed, sectionLabel(e.section))
		}
		id := e.section + ":" + action.Code
		if _, taken := codes[id]; taken || action.Code == "" {
			return nil, packErrorf(PackRenameInvalid, sectionLabel(e.section), e.Key)
		}
		codes[id] = struct{}{}
	}
	for _, e := range entries {
		action, ok := chosen[e]
		if !ok || action.Action != PackActionRename {
			continue
		}
		e.Rename(action.Code)
		for _, section := range r.pack.manifest.Sections {
			r.pack.contents[section].Renamed(e.section, e.Key, action.Code)
		}
	}
	return chosen, nil
}

// run 在调用方的事务中按依赖顺序处理每一项: 跳过、与已有配置相同或冲突的项不写入, 其余在保存点中写入, 校验失败时回滚到保存点并标记为冲突
//
// 返回的错误为包或处理方式不符合要求(可以直接展示)或数据库错误。
func (r *Run) run(tx *gorm.DB, actions []PackAction) ([]PackEntryResult, error) {
	if err := db.Lock(tx, packLockKey); err != nil {
		return nil, err
	}
	entries, err := r.entries()
	if err != nil {
		return nil, err
	}
	chosen, err := r.chooseActions(entries, actions)
	if err != nil {
		return nil, err
	}

	results := make([]PackEntryResult, 0, len(entries))
	pending := make([]condition.PendingReferences, len(entries))
	for i, e := range entries {
		action := chosen[e]
		if action.Action == "" {
			action.Action = PackActionOverwrite
		}
		result := PackEntryResult{Section: e.section, Key: e.Key, Name: e.Name, Action: action.Action}
		if action.Action == PackActionRename {
			result.Code = action.Code
		}
		if result.Status, result.Reason, err = e.Compare(tx); err != nil {
			return nil, err
		}
		// 改名是为了与已有配置并存, 新代码已被使用时不覆盖
		if action.Action == PackActionRename && (result.Status == PackStatusSame || result.Status == PackStatusChanged) {
			result.Status, result.Reason = PackStatusConflict, fmt.Sprintf(PackCodeTaken, action.Code, sectionLabel(e.section))
		}
		if action.Action != PackActionSkip && (result.Status == PackStatusNew || result.Status == PackStatusChanged) {
			if err := db.WithSavePoint(tx, packSavePoint, func() error {
				return e.Apply(pending[i].Collect(tx), result.Status == PackStatusChanged)
			}); err != nil {
				if !packFailure(err) {
					return nil, err
				}
				result.Status, result.Reason = PackStatusConflict, err.Error()
				if db.IsUniqueViolation(err) && e.Taken != "" {
					result.Reason = e.Taken
				}
			}
		}
		results = append(results, result)
	}
	for i, refs := range pending {
		if results[i].Status == PackStatusConflict {
			continue
		}
		if err := refs.Validate(tx); err != nil {
			if !packFailure(err) {
				return nil, err
			}
			results[i].Status, results[i].Reason = PackStatusConflict, err.Error()
		}
	}
	return results, nil
}

// doPreviewPack 解析配置包并在回滚的事务中按处理方式试着导入, 返回每一项的结果; 资源只检查不保存
func doPreviewPack(ctx context.Context, operatorID uint64, data []byte, actions []PackAction) (*PackPreview, error) {
	p, err := readPack(data)
	if err != nil {
		return nil, err
	}
	bypassCtx := cache.Bypass(ctx)
	r := &Run{ctx: bypassCtx, pack: p, operatorID: operatorID, dryRun: true, assets: map[string]*packAssetRef{}}
	var results []PackEntryResult
	err = db.DB(bypassCtx).Transaction(func(tx *gorm.DB) error {
		var err error
		if results, err = r.run(tx, actions); err != nil {
			return err
		}
		return errPackRollback
	})
	if err != nil && !errors.Is(err, errPackRollback) {
		return nil, err
	}
	return &PackPreview{Manifest: p.manifest, Digest: p.digest, Size: p.size, Entries: results}, nil
}

// doImportPack 在一个事务中按处理方式导入配置包并保存导入记录, 全部成功或全部回滚
//
// 有未跳过的冲突项时返回 PackConflicts 和每一项的结果, 不写入任何内容。
func doImportPack(ctx context.Context, operatorID uint64, data []byte, actions []PackAction) (*Import, []PackEntryResult, error) {
	p, err := readPack(data)
	if err != nil {
		return nil, nil, err
	}
	bypassCtx := cache.Bypass(ctx)
	r := &Run{ctx: bypassCtx, pack: p, operatorID: operatorID, assets: map[string]*packAssetRef{}}
	var (
		record  *Import
		results []PackEntryResult
	)
	err = db.DB(bypassCtx).Transaction(func(tx *gorm.DB) error {
		var err error
		if results, err = r.run(tx, actions); err != nil {
			return err
		}
		record = &Import{
			UserID:  operatorID,
			Name:    p.manifest.Name,
			Author:  p.manifest.Author,
			Version: int32(p.manifest.Version),
			Digest:  p.digest,
			Size:    p.size,
			Entries: results,
		}
		conflicts := 0
		for _, result := range results {
			switch {
			case result.Action == PackActionSkip || result.Status == PackStatusSame:
				record.Skipped++
			case result.Status == PackStatusConflict:
				conflicts++
			case result.Status == PackStatusNew:
				record.Created++
			default:
				record.Updated++
			}
		}
		if conflicts > 0 {
			return packErrorf(PackConflicts, conflicts)
		}
		return tx.Create(record).Error
	})
	if err != nil {
		return nil, results, err
	}

	// 事务提交成功后按导入的配置段批量失效跨实例静态配置缓存
	cache.Invalidate(ctx, p.manifest.Sections...)
	return record, results, nil
}
