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
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
)

// PackManifest 配置包的说明, 即包中的 manifest.json
type PackManifest struct {
	Format     string    `json:"format"`  // 固定为 blindcrate-pack
	Version    int       `json:"version"` // 格式版本
	Name       string    `json:"name"`
	Author     string    `json:"author"`
	ExportedAt time.Time `json:"exported_at"`
	Sections   []string  `json:"sections"` // 包含的配置种类, 见 RegisterSection
}

// PackEntryResult 配置包中一项配置的比较或导入结果
type PackEntryResult struct {
	Section string `json:"section"`          // 配置种类, 见 RegisterSection
	Key     string `json:"key"`              // 包中的代码, 品质为等级, 物品为 ID, 设置为设置组的 key
	Name    string `json:"name"`             // 包中的名称
	Status  string `json:"status"`           // 见 PackStatus 开头的常量, 跳过的项为与已有配置比较的结果
	Action  string `json:"action"`           // 见 PackAction 开头的常量
	Code    string `json:"code,omitempty"`   // 改名导入时的新代码
	Reason  string `json:"reason,omitempty"` // 无法导入的原因
}

// PackAction 导入时一项配置的处理方式, 没有提交的项按覆盖处理
type PackAction struct {
	Section string `json:"section"`
	Key     string `json:"key"`
	Action  string `json:"action"` // 见 PackAction 开头的常量
	Code    string `json:"code"`   // 改名导入时的新代码
}

// PackPreview 配置包的预览, 按依赖顺序列出每一项的比较结果
type PackPreview struct {
	Manifest PackManifest      `json:"manifest"`
	Digest   string            `json:"digest"` // 文件的 sha256
	Size     int64             `json:"size"`
	Entries  []PackEntryResult `json:"entries"`
}

// pack 读取后的配置包
type pack struct {
	manifest PackManifest
	digest   string
	size     int64
	contents map[string]Content   // 按配置种类, 只有 manifest 中列出的种类
	images   map[string]*zip.File // 按包中的路径, 如 images/item/ab/abcd.webp
}

func packErrorf(format string, args ...any) error {
	return fault.Invalid(format, args...)
}

// packLockKey 导入和预览在这个咨询锁上排队, 同一时间只有一个导入
const packLockKey = "pack:import"

// packSavePoint 写入每一项前的保存点, 失败时回滚到这里继续处理下一项
const packSavePoint = "pack_entry"

// errPackRollback 预览结束后回滚事务
var errPackRollback = errors.New("pack preview rollback")

// checkPackNames 去掉配置包名称和作者首尾的空白并校验
func checkPackNames(name, author string) (string, string, error) {
	name, author = strings.TrimSpace(name), strings.TrimSpace(author)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || utf8.RuneCountInString(author) > 64 {
		return "", "", packErrorf(PackNameInvalid)
	}
	return name, author, nil
}

// orderPackSections 校验配置种类并按依赖顺序排列, 去掉重复的种类
func orderPackSections(sections []string) ([]string, error) {
	if len(sections) == 0 {
		return nil, packErrorf(PackSectionsRequired)
	}
	for _, section := range sections {
		if sectionOf(section) == nil {
			return nil, packErrorf(PackSectionInvalid, section)
		}
	}
	ordered := make([]string, 0, len(sections))
	for _, section := range sectionList() {
		if slices.Contains(sections, section.Code) {
			ordered = append(ordered, section.Code)
		}
	}
	return ordered, nil
}
