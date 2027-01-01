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
	"testing"
	"time"
)

func TestValueWireFormat(t *testing.T) {
	for _, tc := range []struct {
		current, target Value
		want            string
	}{
		{BoolValue(false), BoolValue(true), `{"current":false,"value":true}`},
		{IntValue(0), IntRange{-1 << 63, 1<<63 - 1}, `{"current":0,"value":["-9223372036854775808","9223372036854775807"]}`},
		{IntValue(1 << 53), IntRange{0, 1 << 53}, `{"current":"9007199254740992","value":[0,"9007199254740992"]}`},
		{TextValue(""), TextList{"a", "b"}, `{"current":"","value":["a","b"]}`},
		{nil, IntValue(0), `{"value":0}`},
	} {
		v := struct {
			Current Value `json:"current,omitempty"`
			Target  Value `json:"value"`
		}{tc.current, tc.target}
		encoded, err := json.Marshal(v)
		if err != nil || string(encoded) != tc.want {
			t.Fatalf("got %s, want %s: %v", encoded, tc.want, err)
		}
	}
}

func TestTimestampTargetPreservesOffsetAndPrecision(t *testing.T) {
	const raw = `["2026-01-01T00:00:00.000Z","2026-01-01T08:00:00.000000001+08:00"]`
	match, target := comparison(Timestamp, Between, []byte(raw), nil)
	b, err := json.Marshal(target)
	if err != nil || string(b) != raw {
		t.Fatal(string(b), err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 1, time.UTC)
	if !match(factValue(at)) || match(factValue(at.Add(time.Nanosecond))) {
		t.Fatal("incorrect timestamp bounds")
	}
}
