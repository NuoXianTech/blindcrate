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

package engine

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

// FactValue 约束业务回调的返回值。
type FactValue interface {
	int64 | bool | string | time.Time | []string
}

// Value 限定编译计划、会话及结果可用的值类型。
type Value interface{ conditionValue() }

type IntValue int64
type BoolValue bool
type TextValue string
type TimeValue struct {
	time.Time
	original string // 仅比较目标保留原始时区和小数位
}
type TimeRange [2]TimeValue
type TextList []string
type IntRange [2]IntValue

func (TimeRange) conditionValue() {}
func (IntValue) conditionValue()  {}
func (BoolValue) conditionValue() {}
func (TextValue) conditionValue() {}
func (TimeValue) conditionValue() {}
func (TextList) conditionValue()  {}
func (IntRange) conditionValue()  {}

// 大整数仅在传输时转为字符串。区间的两个端点分别遵循同一规则。
func (n IntValue) MarshalJSON() ([]byte, error) {
	s := strconv.FormatInt(int64(n), 10)
	if n > safeInteger || n < -safeInteger {
		s = strconv.Quote(s)
	}
	return []byte(s), nil
}

func (v TimeValue) MarshalJSON() ([]byte, error) {
	if v.original != "" {
		return json.Marshal(v.original)
	}
	return v.Time.MarshalJSON()
}

func factValue[T FactValue](value T) Value {
	switch v := any(value).(type) {
	case int64:
		return IntValue(v)
	case bool:
		return BoolValue(v)
	case string:
		return TextValue(v)
	case time.Time:
		return TimeValue{Time: v}
	case []string:
		return TextList(v)
	}
	panic("engine: unsupported fact value")
}

// 结果不能让调用方修改计划或会话缓存中的列表。
func output(v Value) Value {
	if list, ok := v.(TextList); ok {
		return slices.Clone(list)
	}
	return v
}
