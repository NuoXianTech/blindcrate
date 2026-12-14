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

package inventoryadmin

import (
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
)

func TestInventoryAdjustMailContent(t *testing.T) {
	got := inventoryAdjustMailContent(&inventory.Transaction{
		ItemName:      "金怀表",
		Quantity:      2,
		QuantityAfter: 5,
		Remark:        "活动补发",
	})
	want := "管理员已调整你背包中的「金怀表」: +2, 当前数量 5。备注: 活动补发。"
	if got != want {
		t.Errorf("positive with remark: got %q, want %q", got, want)
	}

	got = inventoryAdjustMailContent(&inventory.Transaction{
		ItemName:      "金怀表",
		Quantity:      -1,
		QuantityAfter: 4,
	})
	want = "管理员已调整你背包中的「金怀表」: -1, 当前数量 4。"
	if got != want {
		t.Errorf("negative without remark: got %q, want %q", got, want)
	}
}
