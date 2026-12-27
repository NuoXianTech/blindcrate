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

	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/storage"
	"gorm.io/gorm"
)

// packImage 图片地址在包中的写法: 本站存储的文件写成 images/<key>, 其他地址原样保留
func packImage(url string) string {
	if key, ok := storage.KeyOf(url); ok {
		return packImageDir + key
	}
	return url
}

// packExporter 导出时收集引用到的上传图片
type packExporter struct {
	ctx    context.Context
	store  storage.Storage
	images map[string][]byte // 按包中的路径
	size   int               // 图片的总大小
	err    error             // 读取图片时的第一个错误
}

// image 本站存储的图片打包进 images/ 并返回包中的路径; 文件已不存在时清空地址, 其他地址原样保留
func (ex *packExporter) image(url string) string {
	path := packImage(url)
	key, ok := strings.CutPrefix(path, packImageDir)
	if !ok || ex.err != nil {
		return path
	}
	if _, ok := ex.images[path]; ok {
		return path
	}
	if ex.store == nil {
		if ex.store, ex.err = storage.Default(); ex.err != nil {
			return path
		}
	}
	rc, err := ex.store.Open(ex.ctx, key)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			logger.WarnF(ex.ctx, "[Pack] image %s not found, exported without it", key)
			return ""
		}
		ex.err = err
		return path
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxPackImageSize+1))
	if err != nil {
		ex.err = err
		return path
	}
	if len(data) > maxPackImageSize {
		logger.WarnF(ex.ctx, "[Pack] image %s is too large, exported without it", key)
		return ""
	}
	// 图片超过包的大小上限时提前结束, 不再读取
	if ex.size += len(data); ex.size > maxPackSize {
		ex.err = packErrorf(PackTooLarge, maxPackSize>>20)
		return path
	}
	if len(ex.images) >= maxPackImages {
		ex.err = packErrorf(PackImagesTooMany, maxPackImages)
		return path
	}
	ex.images[path] = data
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

	ex := &packExporter{ctx: ctx, images: map[string][]byte{}}
	files := map[string]any{}
	counts := map[string]int{}
	err = db.DB(ctx).Transaction(func(tx *gorm.DB) error {
		for _, section := range sections {
			value, count, err := sectionOf(section).Export(ctx, tx, ex.image)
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
	paths := make([]string, 0, len(ex.images))
	for path := range ex.images {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		// 图片已经压缩过, 直接存储
		w, err := zw.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store, Modified: manifest.ExportedAt})
		if err != nil {
			return nil, nil, err
		}
		if _, err := w.Write(ex.images[path]); err != nil {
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
