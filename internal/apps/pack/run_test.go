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

import "testing"

func TestSnakeCase(t *testing.T) {
	for in, want := range map[string]string{
		"Code":        "code",
		"SellPrice":   "sell_price",
		"ImageURL":    "image_url",
		"ID":          "id",
		"MinQuantity": "min_quantity",
		"URLPath":     "url_path",
	} {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenameScope(t *testing.T) {
	for _, c := range []struct{ scope, want string }{
		{"venue:dock", "venue:pier"},
		{"venue:dock:pve", "venue:pier:pve"},
		{"venue:dockyard", "venue:dockyard"},
		{"mode:ranked", "mode:ranked"},
		{"all", "all"},
	} {
		if got := RenameScope(c.scope, "dock", "pier"); got != c.want {
			t.Errorf("RenameScope(%q) = %q, want %q", c.scope, got, c.want)
		}
	}
}
