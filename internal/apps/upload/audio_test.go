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

package upload

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

func TestReveal(t *testing.T) {
	wav := func(frames int) []byte {
		b := make([]byte, 44+frames*2)
		copy(b, "RIFF")
		le := binary.LittleEndian
		le.PutUint32(b[4:], uint32(len(b)-8))
		copy(b[8:], "WAVEfmt ")
		le.PutUint32(b[16:], 16)
		le.PutUint16(b[20:], 1)
		le.PutUint16(b[22:], 1)
		le.PutUint32(b[24:], 8000)
		le.PutUint32(b[28:], 16000)
		le.PutUint16(b[32:], 2)
		le.PutUint16(b[34:], 16)
		copy(b[36:], "data")
		le.PutUint32(b[40:], uint32(frames*2))
		return b
	}
	if err := CheckPurpose(context.Background(), PurposeReveal, false); err == nil {
		t.Fatal("player upload allowed")
	}
	src := wav(40000)
	withMeta := append(bytes.Clone(src), []byte("JUNK")...)
	withMeta = append(withMeta, 2, 0, 0, 0, 77, 77)
	binary.LittleEndian.PutUint32(withMeta[4:], uint32(len(withMeta)-8))
	asset, err := processReveal(withMeta)
	if err != nil || !bytes.Equal(asset.data, src) {
		t.Fatalf("normalize: %v", err)
	}
	key, hash := asset.key(PurposeReveal)
	if !isStoredKey(PurposeReveal, key, hash) || isStoredKey(PurposeAvatar, key, hash) {
		t.Fatal(key)
	}
	bad := wav(100)
	bad[34] = 8
	for _, data := range [][]byte{src[:12], wav(0), wav(40001), bad, src[:len(src)-1]} {
		if _, err := processReveal(data); err == nil {
			t.Fatal("invalid WAV accepted")
		}
	}
}
