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

package authadmin

import (
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/task/schedule"
)

func TestBanMailContent(t *testing.T) {
	old := schedule.Location
	schedule.Location = time.FixedZone("UTC+8", 8*3600)
	t.Cleanup(func() { schedule.Location = old })

	until := time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC) // UTC+8 10:30
	if got, want := banMailContent(until, "  违规串通  "), "你的账号已被管理员封禁, 解封时间为 2026-12-01 10:30。原因: 违规串通。"; got != want {
		t.Errorf("with reason: got %q, want %q", got, want)
	}
	if got, want := banMailContent(until, "  "), "你的账号已被管理员封禁, 解封时间为 2026-12-01 10:30。"; got != want {
		t.Errorf("without reason: got %q, want %q", got, want)
	}
}
