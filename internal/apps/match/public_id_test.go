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

package match

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestPublicID(t *testing.T) {
	const raw = "dec0c9c0-769f-4a73-a03d-d909f6d2c8a4"
	const short = "3sDJwHafSnOgPdkJ9tLIpA"
	var id PublicID
	if err := id.Scan(raw); err != nil || id.String() != short {
		t.Fatalf("scan: %v, %v", id, err)
	}
	for _, value := range []PublicID{id, PublicID(uuid.New())} {
		encoded, err := json.Marshal(value)
		if err != nil || string(encoded) != `"`+value.String()+`"` || len(encoded) != 24 {
			t.Fatalf("encode: %s, %v", encoded, err)
		}
		var got PublicID
		if err := json.Unmarshal(encoded, &got); err != nil || got != value {
			t.Fatalf("decode %s: %v, %v", encoded, got, err)
		}
		sqlValue, err := got.Value()
		if err != nil || sqlValue != uuid.UUID(value).String() {
			t.Fatalf("SQL value: %v, %v", sqlValue, err)
		}
	}
	invalidVersion, invalidVariant := id, id
	invalidVersion[6] = 0x70
	invalidVariant[8] = 0
	for _, input := range []string{"", "42", raw, short + "==", short[:21] + "B", short[:21] + "+", invalidVersion.String(), invalidVariant.String(), base64.RawURLEncoding.EncodeToString(make([]byte, 16))} {
		var got PublicID
		if err := got.UnmarshalText([]byte(input)); err == nil {
			t.Errorf("accepted invalid ID %q", input)
		}
	}
}

func TestMatchIDsByAudience(t *testing.T) {
	id := PublicID(uuid.New())
	detail := MatchDetail{Match: Match{ID: 42, PublicID: id}}
	for _, tc := range []struct {
		value any
		field string
		want  any
	}{
		{detail.View(1), "id", id.String()},
		{MatchmakingStatus{MatchID: &id}, "match_id", id.String()},
		{MatchmakingStatus{}, "match_id", nil},
		{detail, "id", float64(42)},
		{detail, "public_id", id.String()},
	} {
		data, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(data, &obj); err != nil {
			t.Fatal(err)
		}
		if v, ok := obj[tc.field]; !ok || v != tc.want {
			t.Errorf("%T: got %s, want %s=%v", tc.value, data, tc.field, tc.want)
		}
		if _, player := tc.value.(MatchView); player && obj["public_id"] != nil {
			t.Errorf("player view contains a duplicate public_id: %s", data)
		}
	}
}
