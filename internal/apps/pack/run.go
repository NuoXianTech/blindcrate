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
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

// Run 一次预览或导入
type Run struct {
	ctx        context.Context
	pack       *pack
	operatorID uint64
	dryRun     bool                     // 预览时只检查资源, 不保存
	assets     map[string]*packAssetRef // 已处理的资源, 按 用途:包中的路径
}

// packAssetRef 包中的一个资源导入后的地址
type packAssetRef struct {
	url   string
	ready bool // 本站已有该资源或已经保存过, 不需要再保存
}

// assetData 读取包中的资源
func (r *Run) assetData(url string) ([]byte, error) {
	f := r.pack.assets[url]
	if f == nil {
		return nil, packErrorf(PackAssetMissing, url)
	}
	if strings.HasPrefix(url, packAudioDir) {
		return readPackFile(f, upload.MaxRevealSize)
	}
	return readPackFile(f, maxPackAssetSize)
}

// resolveAsset 返回包中的资源导入后的地址, 不保存; 不是包中的资源时原样返回
//
// 本站已有内容相同的该资源时直接复用(如导出后再导入), 否则按保存的规则检查并算出重新编码后的地址, 再次导入时与已保存的相同。
func (r *Run) resolveAsset(purpose, url string) (*packAssetRef, error) {
	dir := packImageDir
	if purpose == upload.PurposeReveal {
		dir = packAudioDir
		if url != "" && !strings.HasPrefix(url, dir) {
			return nil, packErrorf(PackFileInvalid, url)
		}
	}
	key, ok := strings.CutPrefix(url, dir)
	if !ok {
		return &packAssetRef{url: url, ready: true}, nil
	}
	cacheKey := purpose + ":" + url
	if ref, ok := r.assets[cacheKey]; ok {
		return ref, nil
	}
	data, err := r.assetData(url)
	if err != nil {
		return nil, err
	}
	ref := &packAssetRef{}
	if ref.url, ref.ready, err = upload.Stored(r.ctx, purpose, key, data); err != nil {
		return nil, err
	}
	if !ref.ready {
		req := &upload.SaveRequest{UserID: r.operatorID, IsAdmin: true, Purpose: purpose, Data: data}
		if ref.url, err = upload.Check(r.ctx, req); err != nil {
			return nil, err
		}
	}
	r.assets[cacheKey] = ref
	return ref, nil
}

// Context 请求的上下文
func (r *Run) Context() context.Context { return r.ctx }

// OperatorID 导入的管理员
func (r *Run) OperatorID() uint64 { return r.operatorID }

// DryRun 是否为预览, 预览在回滚的事务中进行, 不保存资源
func (r *Run) DryRun() bool { return r.dryRun }

// Asset 返回包中的资源导入后的地址, 导入时保存本站还没有的资源, 预览时只检查; 在 Entry.Apply 中使用
func (r *Run) Asset(purpose, url string) (string, error) {
	ref, err := r.resolveAsset(purpose, url)
	if err != nil {
		return "", err
	}
	if r.dryRun || ref.ready {
		return ref.url, nil
	}
	data, err := r.assetData(url)
	if err != nil {
		return "", err
	}
	view, err := upload.Save(r.ctx, &upload.SaveRequest{UserID: r.operatorID, IsAdmin: true, Purpose: purpose, Data: data})
	if err != nil {
		return "", err
	}
	ref.url, ref.ready = view.URL, true
	return ref.url, nil
}

// CompareAsset 把包中的资源换成导入后的地址, 与已有配置的地址比较; 资源不符合要求时返回冲突的原因。在 Entry.Compare 中使用
func (r *Run) CompareAsset(purpose string, url *string) (string, error) {
	ref, err := r.resolveAsset(purpose, *url)
	if err != nil {
		if packFailure(err) {
			return err.Error(), nil
		}
		return "", err
	}
	*url = ref.url
	return "", nil
}

// SameAsset 已有配置的资源地址原样比较, 用作已有配置转为包中格式时的 asset 参数
func SameAsset(url string) string { return url }

// CompareStatus 与已有配置比较: 没有时为新增, 内容相同时为相同, 否则为覆盖; 内容按 JSON 比较, 不受字段顺序影响
func CompareStatus(found bool, current, next any) string {
	if !found {
		return PackStatusNew
	}
	normalize := func(v any) (any, bool) {
		data, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		var out any
		return out, json.Unmarshal(data, &out) == nil
	}
	a, okA := normalize(current)
	b, okB := normalize(next)
	if okA && okB && reflect.DeepEqual(a, b) {
		return PackStatusSame
	}
	return PackStatusChanged
}

// ValidateFields 按保存时的请求参数规则校验, 不符合时返回第一个字段的错误
func ValidateFields(obj any) error {
	err := binding.Validator.ValidateStruct(obj)
	var fieldErrs validator.ValidationErrors
	if errors.As(err, &fieldErrs) && len(fieldErrs) > 0 {
		return fault.Invalid(PackFieldInvalid, snakeCase(fieldErrs[0].Field()))
	}
	return err
}

// snakeCase 字段名转为 JSON 中的写法, 如 SellPrice 转为 sell_price, ImageURL 转为 image_url
func snakeCase(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			// 单词的开头: 前一个是小写, 或者连续大写的最后一个且后面跟着小写
			if i > 0 && (unicode.IsLower(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1]) && unicode.IsUpper(runes[i-1])) {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// packFailure 写入一项配置时的错误是否为校验错误(写明了类别的错误和唯一约束冲突), 其余为数据库等内部错误, 直接中止
func packFailure(err error) bool {
	return db.IsUniqueViolation(err) || fault.KindOf(err) != fault.KindInternal
}

// RenameScope 统计范围中的地图代码改名, 如 venue:dock 和 venue:dock:pve 中的 dock
func RenameScope(scope, old, next string) string {
	prefix := "venue:" + old
	if scope == prefix {
		return "venue:" + next
	}
	if rest, ok := strings.CutPrefix(scope, prefix+":"); ok {
		return "venue:" + next + ":" + rest
	}
	return scope
}

// references 配置种类 -> 引用它的可选值来源, 只在启动前写入
var references = map[string][]string{}

// RegisterReference 登记一种可选值来源保存的是 section 中一项的代码, 由拥有这种配置的模块在 init 中调用
//
// 这一项改名导入时, 包中条件和使用效果的参数里输入方式为 source 的字段一起改为新代码, 见 RenameConditions 和 References;
// 新增的条件类型和效果只要用这种来源作为输入方式, 不用再登记改名的处理。
func RegisterReference(section, source string) {
	if section == "" || source == "" || slices.Contains(references[section], source) {
		panic(fmt.Sprintf("pack: invalid reference %q of section %q", source, section))
	}
	references[section] = append(references[section], source)
}

// References 保存 section 中一项的代码的可选值来源, 见 RegisterReference
func References(section string) []string {
	return slices.Clone(references[section])
}

// RenameConditions 包中 section 的一项改名导入时, 把条件参数中对它的引用一起改为新代码, 条件组里的条件也一起改
//
// 地图改名时改统计范围中的地图代码; 其他配置按 RegisterReference 登记的可选值来源找引用它的参数。
func RenameConditions(conditions []condition.Condition, section, old, next string) {
	sources := references[section]
	if section != PackVenues && len(sources) == 0 {
		return
	}
	condition.Rewrite(conditions, func(input, value string) string {
		switch {
		case section == PackVenues && input == stats.SourceScope:
			return RenameScope(value, old, next)
		case value == old && slices.Contains(sources, input):
			return next
		}
		return value
	})
}
