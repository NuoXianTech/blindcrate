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
	"reflect"
	"strings"
	"testing"
)

func TestQueueKeys(t *testing.T) {
	got := queueKeys("ranked:dock")
	want := []string{
		queueKeyPrefix + "ranked:dock",
		queueUsersKey,
		queueOriginsKey,
		queueModesKey,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queueKeys: got %v, want %v", got, want)
	}
}

func TestBuildUserMatchStatesSQL(t *testing.T) {
	for _, n := range []int{1, 4, 16} {
		sql := buildUserMatchStatesSQL(n)
		if placeholders := strings.Count(sql, "?"); placeholders != 1+n {
			t.Errorf("count=%d: got %d placeholders, want %d; sql=%s", n, placeholders, 1+n, sql)
		}
		if !strings.Contains(sql, "CROSS JOIN LATERAL") || !strings.Contains(sql, "ORDER BY match_id DESC LIMIT 1") {
			t.Errorf("count=%d: missing LATERAL LIMIT 1 index lookup: %s", n, sql)
		}
		if !strings.Contains(sql, activeMatchSelectExpr) {
			t.Errorf("count=%d: missing shared activeMatchSelectExpr: %s", n, sql)
		}
	}
}

func TestQueuedUserIDs(t *testing.T) {
	users := []queuedUser{
		{UserID: 10, JoinedAt: 1000},
		{UserID: 25, JoinedAt: 2000},
		{UserID: 7, JoinedAt: 3000},
	}
	got := queuedUserIDs(users)
	want := []uint64{10, 25, 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queuedUserIDs: got %v, want %v", got, want)
	}
	if empty := queuedUserIDs(nil); len(empty) != 0 {
		t.Errorf("queuedUserIDs(nil): got %v, want empty", empty)
	}
}
