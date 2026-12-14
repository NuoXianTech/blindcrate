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

package walletadmin

import (
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
)

func TestWalletAdjustMailContent(t *testing.T) {
	got := walletAdjustMailContent("筹码", 2, &wallet.Transaction{
		Amount:       123450,
		BalanceAfter: 500000,
		Remark:       "异常补偿",
	})
	want := "管理员已调整你的「筹码」余额: +1,234.50, 当前余额 5,000.00。备注: 异常补偿。"
	if got != want {
		t.Errorf("positive with remark: got %q, want %q", got, want)
	}

	got = walletAdjustMailContent("点券", 0, &wallet.Transaction{
		Amount:       -200,
		BalanceAfter: 800,
	})
	want = "管理员已调整你的「点券」余额: -200, 当前余额 800。"
	if got != want {
		t.Errorf("negative without remark: got %q, want %q", got, want)
	}
}
