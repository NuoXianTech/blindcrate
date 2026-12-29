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
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

type Kind string

const (
	Integer   Kind = "integer"
	Money     Kind = "money"
	Boolean   Kind = "boolean"
	String    Kind = "string"
	Enum      Kind = "enum"
	Timestamp Kind = "timestamp"
	Set       Kind = "set"
)

type Operator string

const (
	Eq          Operator = "eq"
	Ne          Operator = "ne"
	Gt          Operator = "gt"
	Gte         Operator = "gte"
	Lt          Operator = "lt"
	Lte         Operator = "lte"
	Between     Operator = "between"
	In          Operator = "in"
	NotIn       Operator = "not_in"
	Before      Operator = "before"
	After       Operator = "after"
	Contains    Operator = "contains"
	ContainsAny Operator = "contains_any"
	ContainsAll Operator = "contains_all"
)

var operators = map[Kind][]Operator{
	Integer:   {Eq, Ne, Gt, Gte, Lt, Lte, Between},
	Money:     {Eq, Ne, Gt, Gte, Lt, Lte, Between},
	Boolean:   {Eq, Ne},
	String:    {Eq, Ne, In, NotIn},
	Enum:      {Eq, Ne, In, NotIn},
	Timestamp: {Before, After, Between},
	Set:       {Contains, ContainsAny, ContainsAll},
}

const safeInteger = 1<<53 - 1

// 在安全整数范围以外仅接受规范十进制字符串，避免浏览器舍入。
func integer(raw any) (int64, bool) {
	s, quoted := raw.(string)
	if !quoted {
		num, ok := raw.(json.Number)
		if !ok {
			return 0, false
		}
		s = string(num)
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil && strconv.FormatInt(v, 10) == s && quoted == (v > safeInteger || v < -safeInteger)
}

func unsigned(raw any) (uint64, bool) {
	s, quoted := raw.(string)
	if !quoted {
		num, ok := raw.(json.Number)
		if !ok {
			return 0, false
		}
		s = string(num)
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil && strconv.FormatUint(v, 10) == s && quoted == (v > safeInteger)
}

func text(raw any) (string, bool) {
	s, ok := raw.(string)
	return s, ok && s != "" && utf8.RuneCountInString(s) <= 256
}

func instant(raw any) (time.Time, bool) {
	s, ok := text(raw)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

type predicate func(any) bool

// 编译阶段解析目标，执行时只比较同类型的实际值。
func ordered[T any](op Operator, raw any, parse func(any) (T, bool), compare func(T, T) int) predicate {
	var upper T
	if op == Between {
		bounds, ok := raw.([]any)
		if !ok || len(bounds) != 2 {
			return nil
		}
		upper, ok = parse(bounds[1])
		if !ok {
			return nil
		}
		raw = bounds[0]
	}
	target, ok := parse(raw)
	if !ok || op == Between && compare(target, upper) > 0 {
		return nil
	}
	return func(current any) bool {
		v := current.(T)
		c := compare(v, target)
		switch op {
		case Eq:
			return c == 0
		case Ne:
			return c != 0
		case Gt, After:
			return c > 0
		case Gte:
			return c >= 0
		case Lt, Before:
			return c < 0
		case Lte:
			return c <= 0
		case Between:
			return c >= 0 && compare(v, upper) <= 0
		default:
			panic("engine: unsupported comparison")
		}
	}
}

func comparison(kind Kind, op Operator, raw any, choices []string) predicate {
	switch kind {
	case Money, Integer:
		return ordered(op, raw, integer, cmp.Compare[int64])
	case Timestamp:
		return ordered(op, raw, instant, time.Time.Compare)
	case Boolean:
		target, ok := raw.(bool)
		if !ok {
			return nil
		}
		return func(v any) bool { return (v.(bool) == target) == (op == Eq) }
	}
	list := []any{raw}
	if op == In || op == NotIn || op == ContainsAny || op == ContainsAll {
		var ok bool
		list, ok = raw.([]any)
		if !ok || len(list) == 0 || len(list) > MaxValues {
			return nil
		}
	}
	values := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := text(v)
		if !ok || slices.Contains(values, s) || kind == Enum && !slices.Contains(choices, s) {
			return nil
		}
		values = append(values, s)
	}
	if kind == Set {
		return func(current any) bool {
			actual := current.([]string)
			if op == ContainsAll {
				for _, s := range values {
					if !slices.Contains(actual, s) {
						return false
					}
				}
				return true
			}
			return slices.ContainsFunc(values, func(s string) bool { return slices.Contains(actual, s) })
		}
	}
	return func(current any) bool {
		found := slices.Contains(values, current.(string))
		return found != (op == Ne || op == NotIn)
	}
}
