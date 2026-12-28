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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/storage"
)

// readPackFile 读取包中的一个文件, 解压后超过 limit 字节时返回 PackFileInvalid
func readPackFile(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, packErrorf(PackFileInvalid, f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, packErrorf(PackFileInvalid, f.Name)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, packErrorf(PackFileInvalid, f.Name)
	}
	return data, nil
}

// decodePackJSON 严格解析 JSON, 有未知字段或多余内容时返回错误
func decodePackJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after JSON")
	}
	return nil
}

// readPack 解析配置包并校验格式版本; 包不符合要求时返回可以直接展示的错误
func readPack(data []byte) (*pack, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) > maxPackFiles {
		return nil, packErrorf(PackInvalid)
	}
	sum := sha256.Sum256(data)
	p := &pack{digest: hex.EncodeToString(sum[:]), size: int64(len(data)), assets: map[string]*zip.File{}}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if key, ok := assetKey(f.Name); ok {
			if storage.CheckKey(key) != nil || p.assets[f.Name] != nil {
				return nil, packErrorf(PackFileInvalid, f.Name)
			}
			p.assets[f.Name] = f
			continue
		}
		files[f.Name] = f
	}

	f := files[packManifest]
	if f == nil {
		return nil, packErrorf(PackInvalid)
	}
	raw, err := readPackFile(f, maxPackJSONSize)
	if err != nil {
		return nil, err
	}
	if err := decodePackJSON(raw, &p.manifest); err != nil {
		return nil, packErrorf(PackFileInvalid, packManifest)
	}
	if p.manifest.Format != packFormat {
		return nil, packErrorf(PackInvalid)
	}
	if p.manifest.Version != packVersion {
		return nil, packErrorf(PackVersionUnsupported, p.manifest.Version)
	}
	if p.manifest.Name, p.manifest.Author, err = checkPackNames(p.manifest.Name, p.manifest.Author); err != nil {
		return nil, err
	}
	if p.manifest.Sections, err = orderPackSections(p.manifest.Sections); err != nil {
		return nil, err
	}

	p.contents = make(map[string]Content, len(p.manifest.Sections))
	for _, section := range p.manifest.Sections {
		name := section + ".json"
		if files[name] == nil {
			return nil, packErrorf(PackFileInvalid, name)
		}
		raw, err := readPackFile(files[name], maxPackJSONSize)
		if err != nil {
			return nil, err
		}
		content, err := sectionOf(section).Decode(raw)
		if err != nil {
			return nil, packErrorf(PackFileInvalid, name)
		}
		if content.Len() > maxPackEntries {
			return nil, packErrorf(PackTooMany, sectionLabel(section), maxPackEntries)
		}
		p.contents[section] = content
	}
	return p, nil
}
