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

package upload

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReverseKeyRangeEquivalence(t *testing.T) {
	keys := []string{
		"avatar/ab/0123456789abcdef.png",
		"a",
		"z/1.jpg",
		"中文/a.png",
		string([]rune{0x07FF, 'x'}),
		string([]rune{0xD7FF, 'x'}),
	}
	urls := []string{
		"",
		"avatar/ab/0123456789abcdef.png",
		"https://cdn.example.com/uploads/avatar/ab/0123456789abcdef.png",
		"bavatar/ab/0123456789abcdef.png",
		"bvatar/ab/0123456789abcdef.png",
		"vatar/ab/0123456789abcdef.png",
		"avatar/ab/0123456789abcdef.pngx",
		"a",
		"ba",
		"b",
		"https://cdn.example.com/z/1.jpg",
		"https://cdn.example.com/{/1.jpg",
		"https://cdn.example.com/中文/a.png",
		"https://cdn.example.com/丮文/a.png",
		"prefix/" + string([]rune{0x07FF, 'x'}),
		"prefix/" + string([]rune{0x0800, 'x'}),
		"prefix/" + string([]rune{0xD7FF, 'x'}),
		"prefix/" + string([]rune{0xE000, 'x'}),
	}
	for _, key := range keys {
		lower, upper, ok := reverseKeyRange(key)
		if !ok {
			t.Fatalf("reverseKeyRange(%q) returned ok=false", key)
		}
		if !(lower < upper) {
			t.Fatalf("reverseKeyRange(%q): lower %q not < upper %q", key, lower, upper)
		}
		for _, u := range urls {
			rev := string(reverseRunes(u))
			got := u != "" && rev >= lower && rev < upper
			want := strings.HasSuffix(u, key)
			if got != want {
				t.Errorf("key=%q url=%q: range=%v, suffix=%v (rev=%q lower=%q upper=%q)", key, u, got, want, rev, lower, upper)
			}
		}
	}

	if _, _, ok := reverseKeyRange(""); ok {
		t.Errorf("empty key should return ok=false")
	}
	if _, _, ok := reverseKeyRange(string([]rune{utf8.MaxRune, 'a'})); ok {
		t.Errorf("MaxRune leading key should return ok=false")
	}
}

func TestBuildUnreferencedURLCond(t *testing.T) {
	refs := []reference{
		{table: "users", column: "avatar_url"},
		{table: "settings", column: "value", isJSON: true},
		{table: "items", column: "image_url"},
	}
	got := buildUnreferencedURLCond(refs)
	if strings.Contains(got, "settings") {
		t.Errorf("URL SQL should exclude JSON refs, got %s", got)
	}
	if !strings.Contains(got, `REVERSE(avatar_url) COLLATE "C" >= REVERSE(uploads.key)`) {
		t.Errorf("missing indexed REVERSE range for users.avatar_url: %s", got)
	}
	if !strings.Contains(got, `REVERSE(image_url) COLLATE "C" >= REVERSE(uploads.key)`) {
		t.Errorf("missing indexed REVERSE range for items.image_url: %s", got)
	}
	if got := buildUnreferencedURLCond([]reference{{table: "settings", column: "value", isJSON: true}}); got != "TRUE" {
		t.Errorf("JSON-only refs should return TRUE, got %q", got)
	}
}

func TestBuildUnreferencedCond(t *testing.T) {
	refs := []reference{
		{table: "users", column: "avatar_url"},
		{table: "settings", column: "value", isJSON: true},
	}
	key := "avatar/ab/1234.png"
	lower, upper, ok := reverseKeyRange(key)
	if !ok {
		t.Fatalf("expected valid reverse range for %q", key)
	}
	cond, args := buildUnreferencedCond(refs, key)
	if !strings.Contains(cond, `REVERSE(avatar_url) COLLATE "C" >= ? AND REVERSE(avatar_url) COLLATE "C" < ?`) {
		t.Errorf("unexpected URL cond: %s", cond)
	}
	if !strings.Contains(cond, "STRPOS(value::text, ?) > 0") {
		t.Errorf("unexpected JSON cond: %s", cond)
	}
	if len(args) != 3 || args[0] != lower || args[1] != upper || args[2] != key {
		t.Errorf("unexpected args: %#v", args)
	}

	// 不可构区间时回退到 RIGHT 匹配
	fallbackKey := string([]rune{utf8.MaxRune, 'a'})
	cond, args = buildUnreferencedCond(refs[:1], fallbackKey)
	if !strings.Contains(cond, "RIGHT(avatar_url, LENGTH(?)) = ?") {
		t.Errorf("expected RIGHT fallback, got %s", cond)
	}
	if len(args) != 2 || args[0] != fallbackKey || args[1] != fallbackKey {
		t.Errorf("unexpected fallback args: %#v", args)
	}
}

func TestIsReferencedInJSON(t *testing.T) {
	texts := []string{
		`{"logo_url":"https://cdn.example.com/site/ab/1111.png"}`,
		`{"banner_url":""}`,
	}
	if !isReferencedInJSON("site/ab/1111.png", texts) {
		t.Errorf("expected referenced key to match")
	}
	if isReferencedInJSON("site/ab/2222.png", texts) {
		t.Errorf("expected unreferenced key not to match")
	}
	if isReferencedInJSON("", texts) {
		t.Errorf("empty key should not match")
	}
}
