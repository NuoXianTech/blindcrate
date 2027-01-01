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

package options

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

type Mode string

const (
	All     Mode = "all"
	None    Mode = "none"
	Include Mode = "include"
	Exclude Mode = "exclude"
)

// Scope 的零值拒绝访问。只允许构造明确的授权范围，选项目录变更不改写已保存的范围。
type Scope[K Key] struct {
	mode   Mode
	values []K
}

func NewScope[K Key](mode Mode, values []K) (Scope[K], error) {
	switch mode {
	case All, None:
		if values != nil {
			return Scope[K]{}, errors.New("全部允许或全部禁止时不能指定资源")
		}
	case Include, Exclude:
		if len(values) == 0 {
			return Scope[K]{}, errors.New("请至少选择一项资源")
		}
		seen := make(map[K]bool, len(values))
		for _, key := range values {
			if !key.valid() || seen[key] {
				return Scope[K]{}, errors.New("资源标识无效或重复")
			}
			seen[key] = true
		}
	default:
		return Scope[K]{}, errors.New("未知的授权模式")
	}
	return Scope[K]{mode: mode, values: slices.Clone(values)}, nil
}

func AllowAll[K Key]() Scope[K] { return Scope[K]{mode: All} }
func DenyAll[K Key]() Scope[K]  { return Scope[K]{mode: None} }

// Intersect 保留两层都允许的资源，不依赖当前目录。两份排除列表取并集，
// 以便新资源也遵循原来的授权语义。任一层未设置时拒绝访问。
func (s Scope[K]) Intersect(other Scope[K]) Scope[K] {
	if s.mode == "" || other.mode == "" || s.mode == None || other.mode == None {
		return DenyAll[K]()
	}
	if s.mode == All {
		return other
	}
	if other.mode == All {
		return s
	}
	if s.mode == Exclude && other.mode == Include {
		return other.Intersect(s)
	}
	if s.mode == Include {
		var values []K
		for _, v := range s.values {
			if other.Allows(v) {
				values = append(values, v)
			}
		}
		if len(values) == 0 {
			return DenyAll[K]()
		}
		return Scope[K]{mode: Include, values: values}
	}
	values := s.Values()
	for _, v := range other.values {
		if s.Allows(v) {
			values = append(values, v)
		}
	}
	return Scope[K]{mode: Exclude, values: values}
}

func (s Scope[K]) Mode() Mode  { return s.mode }
func (s Scope[K]) Values() []K { return slices.Clone(s.values) }

// Allows 只检查这一层授权。调用方还必须检查资源开放状态和上级授权。
func (s Scope[K]) Allows(key K) bool {
	if !key.valid() {
		return false
	}
	switch s.mode {
	case All:
		return true
	case Include:
		return slices.Contains(s.values, key)
	case Exclude:
		return !slices.Contains(s.values, key)
	default:
		return false
	}
}

// ScopeData 供 JSON 输出和接口描述使用，输入仍由 Scope 严格解析。
type ScopeData[K Key] struct {
	Mode   Mode `json:"mode" binding:"required"`
	Values []K  `json:"values,omitempty"` // 仅 include 和 exclude 模式使用，至少一项
}

func (s Scope[K]) Data() ScopeData[K] {
	return ScopeData[K]{Mode: s.mode, Values: s.Values()}
}

func (s Scope[K]) MarshalJSON() ([]byte, error) {
	if s.mode == "" {
		return nil, errors.New("缺少授权范围")
	}
	return json.Marshal(s.Data())
}

// 逐字段读取，防止重复的 mode 覆盖限制，也拒绝旧字符串和数组格式。
func (s *Scope[K]) UnmarshalJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return errors.New("授权范围必须是对象")
	}
	var mode Mode
	var values []K
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		switch key {
		case "mode":
			if mode != "" || dec.Decode(&mode) != nil || mode == "" {
				return errors.New("授权模式无效或重复")
			}
		case "values":
			if values != nil || dec.Decode(&values) != nil || values == nil {
				return errors.New("资源列表无效或重复")
			}
		default:
			return errors.New("未知的授权字段")
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	next, err := NewScope(mode, values)
	if err != nil {
		return err
	}
	*s = next
	return nil
}
