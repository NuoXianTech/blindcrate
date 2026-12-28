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
	"encoding/binary"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/storage"
)

const PurposeReveal = "reveal"
const MaxRevealSize = 1 << 20

func init() {
	purposes[PurposeReveal] = purposeSpec{adminOnly: true}
}

// ValidRevealURL 只引用本站上传的揭晓音效。
func ValidRevealURL(url string) bool {
	if url == "" {
		return true
	}
	key, ok := storage.KeyOf(url)
	if !ok || !strings.HasPrefix(key, PurposeReveal+"/") {
		return false
	}
	hash := strings.TrimSuffix(key[strings.LastIndexByte(key, '/')+1:], ".wav")
	return len(hash) == 64 && isStoredKey(PurposeReveal, key, hash)
}

// processReveal 只保留 PCM 格式和采样数据，去掉录音附带的元数据。
func processReveal(data []byte) (*processed, error) {
	invalid := fault.Invalid("请上传 5 秒以内的 16 位 PCM WAV 音效，采样率 8–48 kHz，单声道或双声道")
	le := binary.LittleEndian
	if len(data) < 44 || len(data) > MaxRevealSize || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" || int(le.Uint32(data[4:])) != len(data)-8 {
		return nil, invalid
	}
	var format, samples []byte
	for rest := data[12:]; len(rest) > 0; {
		if len(rest) < 8 {
			return nil, invalid
		}
		n := int(le.Uint32(rest[4:]))
		if n < 0 || n > len(rest)-8 {
			return nil, invalid
		}
		end := 8 + n + n%2
		if end > len(rest) {
			return nil, invalid
		}
		switch string(rest[:4]) {
		case "fmt ":
			if n < 16 || format != nil {
				return nil, invalid
			}
			format = rest[8:24]
		case "data":
			if samples != nil {
				return nil, invalid
			}
			samples = rest[8 : 8+n]
		}
		rest = rest[end:]
	}
	if format == nil || len(samples) == 0 {
		return nil, invalid
	}
	channels := int(le.Uint16(format[2:]))
	rate := int(le.Uint32(format[4:]))
	frame := channels * 2
	if le.Uint16(format) != 1 || channels < 1 || channels > 2 || rate < 8000 || rate > 48000 ||
		le.Uint16(format[14:]) != 16 || int(le.Uint16(format[12:])) != frame || int(le.Uint32(format[8:])) != frame*rate ||
		len(samples)%frame != 0 || len(samples) > 5*frame*rate {
		return nil, invalid
	}
	out := make([]byte, 44+len(samples))
	copy(out, "RIFF")
	le.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	le.PutUint32(out[16:], 16)
	copy(out[20:], format)
	copy(out[36:], "data")
	le.PutUint32(out[40:], uint32(len(samples)))
	copy(out[44:], samples)
	return &processed{data: out, ext: ".wav", contentType: "audio/wav"}, nil
}
