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
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
)

func TestAgentModes(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		min, max int
		practice bool
	}{{venue.ModeAI, 4, 4, true}, {venue.ModePve, 1, 1, true}, {venue.ModeRanked, rankedMinHumans, 4, false}} {
		vm := venueMode{kind: tc.kind, venue: &venue.Venue{IsEnabled: true, PveEnabled: true, RankedEnabled: true}}
		vm.venue.Pve.PracticeOnly = true
		if (economyMode(tc.kind) == venue.ModePve) != tc.practice {
			t.Fatal(tc.kind)
		}
		practice, err := vm.practice(nil, 1)
		if err != nil || practice != tc.practice || vm.MinHumans() != tc.min || vm.MaxHumans() != tc.max || !vm.venue.ModeEnabled(tc.kind) {
			t.Fatal(tc.kind)
		}
	}
}
