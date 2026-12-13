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

package stats

import (
	"strings"
	"testing"
)

func TestPrefixUpperBound(t *testing.T) {
	if got := prefixUpperBound(periodDayPrefix); got != "day;" {
		t.Errorf("day bound: got %q, want %q", got, "day;")
	}
	if got := prefixUpperBound(periodWeekPrefix); got != "week;" {
		t.Errorf("week bound: got %q, want %q", got, "week;")
	}

	samples := []string{
		"total",
		"day:",
		"day:2026-01-01",
		"day:9999-12-31",
		"day;",
		"day_other",
		"week:2026-W01",
		"week;",
		"season:s1",
	}
	for _, prefix := range []string{periodDayPrefix, periodWeekPrefix} {
		upper := prefixUpperBound(prefix)
		for _, sample := range samples {
			got := sample >= prefix && sample < upper
			want := strings.HasPrefix(sample, prefix)
			if got != want {
				t.Errorf("prefix=%q sample=%q: range=%v, HasPrefix=%v", prefix, sample, got, want)
			}
		}
	}

	// 含有引号或非可打印 ASCII 的非法前缀应触发 panic, 避免拼出非法字面量
	for _, invalid := range []string{"", "day'", "day&", "day~", "day\n"} {
		func(prefix string) {
			defer func() {
				if recover() == nil {
					t.Errorf("prefixUpperBound(%q) expected panic", prefix)
				}
			}()
			prefixUpperBound(prefix)
		}(invalid)
	}
}

func TestBuildCleanupPrefixSQLMatchesPartialIndex(t *testing.T) {
	daySQL := buildCleanupPrefixSQL(cleanupTarget{table: "stats", column: "period"}, periodDayPrefix)
	if !strings.Contains(daySQL, `period COLLATE "C" >= 'day:' AND period COLLATE "C" < 'day;' AND period COLLATE "C" < ?`) {
		t.Errorf("day SQL missing partial index predicate bounds: %s", daySQL)
	}

	weekSQL := buildCleanupPrefixSQL(cleanupTarget{table: "mission_claims", column: "period"}, periodWeekPrefix)
	if !strings.Contains(weekSQL, `DELETE FROM mission_claims WHERE ctid IN (SELECT ctid FROM mission_claims WHERE period COLLATE "C" >= 'week:' AND period COLLATE "C" < 'week;' AND period COLLATE "C" < ? LIMIT ?)`) {
		t.Errorf("week SQL mismatch: %s", weekSQL)
	}
}
