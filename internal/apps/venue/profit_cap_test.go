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

package venue

import "testing"

func TestPracticeOnly(t *testing.T) {
	for _, tc := range []struct {
		only          bool
		global, local int64
		want          bool
	}{
		{false, 99, 49, false}, {false, 100, 20, true}, {false, 75, 50, true}, {false, 101, 51, true}, {true, 0, 0, true},
	} {
		caps := []ProfitCap{{Scope: "mode:pve", Limit: 100, Profit: tc.global}, {Scope: "venue:dock:pve", Limit: 50, Profit: tc.local}}
		if PracticeOnly(tc.only, caps) != tc.want {
			t.Fatal(tc)
		}
	}
	if PracticeOnly(false, nil) {
		t.Fatal("unlimited map")
	}
}
