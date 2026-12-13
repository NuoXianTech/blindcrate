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

package auction

import (
	"strings"
	"testing"
)

func TestBuildSuspectsSQL(t *testing.T) {
	allSQL := buildSuspectsSQL(nil)
	if allSQL != suspectPairsSQL {
		t.Errorf("nil reviewed should return base suspectPairsSQL")
	}

	reviewedTrue := true
	if got := buildSuspectsSQL(&reviewedTrue); !strings.HasSuffix(got, "AND r.last_match_id >= p.last_match_id") {
		t.Errorf("reviewed=true mismatch: %s", got)
	}

	reviewedFalse := false
	if got := buildSuspectsSQL(&reviewedFalse); !strings.HasSuffix(got, "AND (r.last_match_id IS NULL OR r.last_match_id < p.last_match_id)") {
		t.Errorf("reviewed=false mismatch: %s", got)
	}
}

func TestBuildSuspectsPageSQL(t *testing.T) {
	base := buildSuspectsSQL(nil)
	pageSQL := buildSuspectsPageSQL(base)
	if !strings.Contains(pageSQL, "SELECT suspects.*, COUNT(*) OVER() AS total_count FROM (") {
		t.Errorf("missing window total_count projection: %s", pageSQL)
	}
	if !strings.Contains(pageSQL, "ORDER BY suspects.low_wins DESC, suspects.matches DESC, suspects.last_match_id DESC LIMIT @limit OFFSET @offset") {
		t.Errorf("missing ordering or pagination clause: %s", pageSQL)
	}
}
