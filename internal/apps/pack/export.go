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
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/storage"
	"gorm.io/gorm"
)

func assetKey(path string) (string, bool) {
	if key, ok := strings.CutPrefix(path, packAudioDir); ok {
		return key, true
	}
	return strings.CutPrefix(path, packImageDir)
}

// packAsset 把本站上传的资源地址转成包内路径
func packAsset(url string) string {
	if key, ok := storage.KeyOf(url); ok {
		if strings.HasPrefix(key, upload.PurposeReveal+"/") {
			return packAudioDir + key
		}
		return packImageDir + key
	}
	return url
}

// packExporter 导出时收集引用到的上传资源
type packExporter struct {
	ctx    context.Context
	store  storage.Storage
	assets map[string][]byte // 按包中的路径
	size   int               // 资源的总大小
	err    error             // 读取资源时的第一个错误
}

// asset 收集文件并返回包内路径，缺失图片时沿用原有的清空规则
func (ex *packExporter) asset(url string) string {
	path := packAsset(url)
	key, ok := assetKey(path)
	if !ok || ex.err != nil {
		return path
	}
	if _, ok := ex.assets[path]; ok {
		return path
	}
	if ex.store == nil {
		if ex.store, ex.err = storage.Default(); ex.err != nil {
			return path
		}
	}
	rc, err := ex.store.Open(ex.ctx, key)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !strings.HasPrefix(path, packAudioDir) {
			logger.WarnF(ex.ctx, "[Pack] image %s not found, exported without it", key)
			return ""
		}
		ex.err = err
		return path
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxPackAssetSize+1))
	if err != nil {
		ex.err = err
		return path
	}
	if len(data) > maxPackAssetSize {
		logger.WarnF(ex.ctx, "[Pack] image %s is too large, exported without it", key)
		return ""
	}
	// 资源超过包的大小上限时提前结束, 不再读取
	if ex.size += len(data); ex.size > maxPackSize {
		ex.err = packErrorf(PackTooLarge, maxPackSize>>20)
		return path
	}
	if len(ex.assets) >= maxPackAssets {
		ex.err = packErrorf(PackAssetsTooMany, maxPackAssets)
		return path
	}
	ex.assets[path] = data
	return path
}

// doExportPack 导出选中的配置种类, 返回 zip 文件和每种配置的条数
//
// 在只读的可重复读事务中读取, 各种配置之间的引用一致; 已删除的物品、地图和商品不导出, 设置只导出游戏分类且不含密钥字段。
func doExportPack(ctx context.Context, req *ExportPackRequest) ([]byte, map[string]int, error) {
	name, author, err := checkPackNames(req.Name, req.Author)
	if err != nil {
		return nil, nil, err
	}
	sections, err := orderPackSections(req.Sections)
	if err != nil {
		return nil, nil, err
	}

	ex := &packExporter{ctx: ctx, assets: map[string][]byte{}}
	files := map[string]any{}
	counts := map[string]int{}
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		for _, section := range sections {
			value, count, err := sectionOf(section).Export(ctx, tx, ex.asset)
			if err != nil {
				return err
			}
			if ex.err != nil {
				return ex.err
			}
			if count > maxPackEntries {
				return packErrorf(PackTooMany, sectionLabel(section), maxPackEntries)
			}
			files[section], counts[section] = value, count
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeJSON := func(name string, v any) error {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	manifest := PackManifest{
		Format:     packFormat,
		Version:    packVersion,
		Name:       name,
		Author:     author,
		ExportedAt: time.Now().UTC().Truncate(time.Second),
		Sections:   sections,
	}
	if err := writeJSON(packManifest, manifest); err != nil {
		return nil, nil, err
	}
	for _, section := range sections {
		if err := writeJSON(section+".json", files[section]); err != nil {
			return nil, nil, err
		}
	}
	paths := make([]string, 0, len(ex.assets))
	for path := range ex.assets {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		// 资源已经压缩过, 直接存储
		w, err := zw.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store, Modified: manifest.ExportedAt})
		if err != nil {
			return nil, nil, err
		}
		if _, err := w.Write(ex.assets[path]); err != nil {
			return nil, nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	if buf.Len() > maxPackSize {
		return nil, nil, packErrorf(PackTooLarge, maxPackSize>>20)
	}
	return buf.Bytes(), counts, nil
}
