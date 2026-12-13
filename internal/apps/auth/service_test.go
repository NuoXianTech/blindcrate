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

package auth

import (
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
)

func TestCheckRegistrationPolicy(t *testing.T) {
	cases := []struct {
		name     string
		settings settings.AuthSettings
		hasUser  bool
		email    string
		wantErr  string
	}{
		{
			name:     "first user allowed when register closed and email required",
			settings: settings.AuthSettings{RegisterEnabled: false, RegisterEmailRequired: true},
			hasUser:  false,
			email:    "",
			wantErr:  "",
		},
		{
			name:     "subsequent user blocked when register closed",
			settings: settings.AuthSettings{RegisterEnabled: false, RegisterEmailRequired: false},
			hasUser:  true,
			email:    "",
			wantErr:  RegisterClosed,
		},
		{
			name:     "subsequent user requires email when email required",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: true},
			hasUser:  true,
			email:    "",
			wantErr:  EmailRequired,
		},
		{
			name:     "subsequent user allowed with email",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: true},
			hasUser:  true,
			email:    "player@example.com",
			wantErr:  "",
		},
		{
			name:     "subsequent user allowed without email when optional",
			settings: settings.AuthSettings{RegisterEnabled: true, RegisterEmailRequired: false},
			hasUser:  true,
			email:    "",
			wantErr:  "",
		},
	}

	for _, c := range cases {
		err := checkRegistrationPolicy(&c.settings, c.hasUser, c.email)
		if c.wantErr == "" {
			if err != nil {
				t.Errorf("%s: got err %v, want nil", c.name, err)
			}
			continue
		}
		if err == nil || err.Error() != c.wantErr {
			t.Errorf("%s: got err %v, want %q", c.name, err, c.wantErr)
		}
	}
}
