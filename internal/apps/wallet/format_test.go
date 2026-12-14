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

package wallet

import "testing"

func TestFormatAmount(t *testing.T) {
	cases := []struct {
		amount   int64
		decimals int16
		want     string
	}{
		{0, 0, "0"},
		{1234567, 0, "1,234,567"},
		{123450, 2, "1,234.50"},
		{5, 2, "0.05"},
		{-123450, 2, "-1,234.50"},
		{-999, 0, "-999"},
	}
	for _, c := range cases {
		if got := FormatAmount(c.amount, c.decimals); got != c.want {
			t.Errorf("FormatAmount(%d, %d) = %q, want %q", c.amount, c.decimals, got, c.want)
		}
	}
}
