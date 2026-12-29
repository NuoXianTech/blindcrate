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

// 数字字面量必须规范，且仅在安全整数范围外允许使用字符串。
func decimal(raw json.RawMessage) (string, bool) {
	if s, quoted := stringValue(raw); quoted {
		return s, true
	}
	return string(raw), false
}

func integer(raw json.RawMessage) (int64, bool) {
	s, quoted := decimal(raw)
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil && strconv.FormatInt(v, 10) == s && quoted == (v > safeInteger || v < -safeInteger)
}

func unsigned(raw json.RawMessage) (uint64, bool) {
	s, quoted := decimal(raw)
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil && strconv.FormatUint(v, 10) == s && quoted == (v > safeInteger)
}

func boolean(raw json.RawMessage) (BoolValue, bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func validText(s string) bool { return s != "" && utf8.RuneCountInString(s) <= 256 }

func texts(raw json.RawMessage, list bool, choices []string) (TextList, bool) {
	var items TextList
	if list {
		if json.Unmarshal(raw, &items) != nil || items == nil || len(items) > MaxValues {
			return nil, false
		}
	} else {
		item, ok := stringValue(raw)
		if !ok {
			return nil, false
		}
		items = TextList{item}
	}
	for i, s := range items {
		if !validText(s) || slices.Contains(items[:i], s) || len(choices) > 0 && !slices.Contains(choices, s) {
			return nil, false
		}
	}
	return items, true
}

func instant(raw json.RawMessage) (TimeValue, bool) {
	s, ok := stringValue(raw)
	if !ok || !validText(s) {
		return TimeValue{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return TimeValue{Time: t, original: s}, err == nil
}

type predicate func(Value) bool

// 实际值由事实定义保证类型，错误类型绝不因 ne 或 not_in 而通过。
func ordered[T interface{ IntValue | TimeValue }](op Operator, target, upper T, compare func(T, T) int) predicate {
	return func(current Value) bool {
		v, ok := current.(T)
		if !ok {
			return false
		}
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
			return false
		}
	}
}

func comparison(kind Kind, op Operator, raw json.RawMessage, choices []string) (predicate, Value) {
	if !slices.Contains(operators[kind], op) {
		return nil, nil
	}
	var high json.RawMessage
	if op == Between {
		var bounds []json.RawMessage
		if json.Unmarshal(raw, &bounds) != nil || len(bounds) != 2 {
			return nil, nil
		}
		raw, high = bounds[0], bounds[1]
	}
	switch kind {
	case Integer, Money:
		lo, ok := integer(raw)
		if !ok {
			return nil, nil
		}
		var target Value = IntValue(lo)
		var hi int64
		if op == Between {
			hi, ok = integer(high)
			if !ok || hi < lo {
				return nil, nil
			}
			target = IntRange{IntValue(lo), IntValue(hi)}
		}
		return ordered(op, IntValue(lo), IntValue(hi), cmp.Compare[IntValue]), target
	case Timestamp:
		lo, ok := instant(raw)
		if !ok {
			return nil, nil
		}
		var target Value = lo
		var hi TimeValue
		if op == Between {
			hi, ok = instant(high)
			if !ok || hi.Before(lo.Time) {
				return nil, nil
			}
			target = TimeRange{lo, hi}
		}
		return ordered(op, lo, hi, func(a, b TimeValue) int { return a.Compare(b.Time) }), target
	case Boolean:
		target, ok := boolean(raw)
		if !ok {
			return nil, nil
		}
		return func(current Value) bool {
			v, ok := current.(BoolValue)
			return ok && (v == target) == (op == Eq)
		}, target
	}
	list := op == In || op == NotIn || op == ContainsAny || op == ContainsAll
	if kind != Enum {
		choices = nil
	}
	values, ok := texts(raw, list, choices)
	if !ok || len(values) == 0 {
		return nil, nil
	}
	var target Value = values
	if !list {
		target = TextValue(values[0])
	}
	if kind == Set {
		return func(current Value) bool {
			actual, ok := current.(TextList)
			if !ok {
				return false
			}
			if op == ContainsAll {
				for _, s := range values {
					if !slices.Contains(actual, s) {
						return false
					}
				}
				return true
			}
			return slices.ContainsFunc(values, func(s string) bool { return slices.Contains(actual, s) })
		}, target
	}
	return func(current Value) bool {
		v, ok := current.(TextValue)
		return ok && slices.Contains(values, string(v)) != (op == Ne || op == NotIn)
	}, target
}
