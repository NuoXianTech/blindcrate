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

// Package options 定义资源选项和授权范围的传输协议。
package options

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// ID 在服务端保留整数类型，传给浏览器时始终使用十进制字符串。
type ID uint64

func (id ID) MarshalJSON() ([]byte, error) {
	if id == 0 {
		return nil, errors.New("资源 ID 必须大于零")
	}
	return json.Marshal(strconv.FormatUint(uint64(id), 10))
}

func (id *ID) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != s {
		return errors.New("无效的资源 ID")
	}
	*id = ID(n)
	return nil
}

func (Code) validText(v Code) bool { return v.valid() }
func (ID) validText(v Code) bool {
	n, err := strconv.ParseUint(string(v), 10, 64)
	return err == nil && n > 0 && ID(n).text() == string(v)
}

type Code string

type Key interface {
	Code | ID
	valid() bool
	validText(Code) bool
	text() string
}

// 资源存在性、可见性和业务格式由对应来源校验。
func (code Code) valid() bool { return code != "" && string(code) == strings.TrimSpace(string(code)) }
func (id ID) valid() bool     { return id > 0 }

type Option[K Key] struct {
	Value    K      `json:"value"`
	Label    string `json:"label"`
	Hint     string `json:"hint,omitempty"`
	Image    string `json:"image,omitempty"`
	Quality  int16  `json:"quality,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type Page[K Key] struct {
	Items      []Option[K] `json:"items"`
	NextCursor string      `json:"next_cursor,omitempty"`
}
