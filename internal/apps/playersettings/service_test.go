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
package playersettings

import (
	"testing"

	"github.com/gin-gonic/gin/binding"
)

func TestAudioPatch(t *testing.T) {
	s := defaultSettings()
	if s.MasterVolume != 70 || s.MusicVolume != 40 || s.SFXVolume != 80 || s.UIVolume != 60 || s.AudioMuted || !s.PauseOnHidden {
		t.Fatal(s)
	}
	s.KeepOneCollectible = true
	zero, off := 0, false
	req := UpdateRequest{MasterVolume: &zero, PauseOnHidden: &off}
	if !s.apply(&req) || s.MasterVolume != 0 || s.PauseOnHidden || s.MusicVolume != 40 || !s.KeepOneCollectible {
		t.Fatal(s)
	}
	if s.apply(&req) {
		t.Fatal("identical patch must not bump version")
	}
	if !s.apply(&UpdateRequest{KeepOneCollectible: &off}) || s.MasterVolume != 0 || s.PauseOnHidden {
		t.Fatal(s)
	}
}
func TestVolumeBounds(t *testing.T) {
	var version int64
	for _, v := range []int{-1, 0, 100, 101} {
		req := UpdateRequest{Version: &version, MasterVolume: &v, MusicVolume: &v, SFXVolume: &v, UIVolume: &v}
		if err := binding.Validator.ValidateStruct(req); (err == nil) != (v >= 0 && v <= 100) {
			t.Errorf("volume %d: %v", v, err)
		}
	}
}
