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
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
)

// encode 生成一张 w×h 的测试图片, alpha 为 true 时左上角透明
func encode(t *testing.T, w, h int, format string, alpha bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	if alpha {
		img.Set(0, 0, color.NRGBA{})
	}
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "webp":
		err = nativewebp.Encode(&buf, img, nil)
	default:
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withOrientation 在 jpeg 的 SOI 之后插入只有方向标签的 EXIF 段
func withOrientation(data []byte, orientation uint16) []byte {
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	entry := make([]byte, 12)
	binary.BigEndian.PutUint16(entry[0:], 0x0112)
	binary.BigEndian.PutUint16(entry[2:], 3)
	binary.BigEndian.PutUint32(entry[4:], 1)
	binary.BigEndian.PutUint16(entry[8:], orientation)
	payload := append(append([]byte("Exif\x00\x00"), tiff...), entry...)
	payload = append(payload, 0, 0, 0, 0)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	out := append([]byte{}, data[:2]...)
	out = append(append(out, seg...), payload...)
	return append(out, data[2:]...)
}

func TestProcess(t *testing.T) {
	cases := []struct {
		name          string
		data          []byte
		spec          purposeSpec
		contentType   string
		ext           string
		width, height int
		expectAlpha   bool
	}{
		{"opaque png to jpeg", encode(t, 40, 20, "png", false), purposeSpec{maxSide: 512}, contentTypeJPEG, ".jpg", 40, 20, false},
		{"alpha png to webp", encode(t, 40, 20, "png", true), purposeSpec{maxSide: 512}, contentTypeWebP, ".webp", 40, 20, true},
		{"jpeg resized", encode(t, 200, 100, "jpeg", false), purposeSpec{maxSide: 64}, contentTypeJPEG, ".jpg", 64, 32, false},
		{"tall alpha resized", encode(t, 50, 200, "png", true), purposeSpec{maxSide: 100}, contentTypeWebP, ".webp", 25, 100, true},
		{"opaque webp to jpeg", encode(t, 60, 40, "webp", false), purposeSpec{maxSide: 512}, contentTypeJPEG, ".jpg", 60, 40, false},
		{"alpha webp kept as webp", encode(t, 60, 40, "webp", true), purposeSpec{maxSide: 512}, contentTypeWebP, ".webp", 60, 40, true},
		{"jpeg rotated", withOrientation(encode(t, 60, 30, "jpeg", false), 6), purposeSpec{maxSide: 512}, contentTypeJPEG, ".jpg", 30, 60, false},
		{"jpeg rotated and resized", withOrientation(encode(t, 200, 100, "jpeg", false), 8), purposeSpec{maxSide: 50}, contentTypeJPEG, ".jpg", 25, 50, false},
		{"square cropped opaque png to jpeg", encode(t, 90, 30, "png", false), purposeSpec{square: true, maxSide: 512}, contentTypeJPEG, ".jpg", 30, 30, false},
		{"square cropped removes edge alpha", encode(t, 90, 30, "png", true), purposeSpec{square: true, maxSide: 512}, contentTypeJPEG, ".jpg", 30, 30, false},
		{"square cropped and resized", withOrientation(encode(t, 400, 300, "jpeg", false), 6), purposeSpec{square: true, maxSide: 100}, contentTypeJPEG, ".jpg", 100, 100, false},
	}
	for _, c := range cases {
		got, err := process(c.data, c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.contentType != c.contentType || got.ext != c.ext || got.width != c.width || got.height != c.height {
			t.Errorf("%s: got %s (%s) %dx%d, want %s (%s) %dx%d", c.name, got.contentType, got.ext, got.width, got.height, c.contentType, c.ext, c.width, c.height)
		}
		if detected := http.DetectContentType(got.data); detected != c.contentType {
			t.Errorf("%s: detected %s, want %s", c.name, detected, c.contentType)
		}
		decoded, _, err := image.Decode(bytes.NewReader(got.data))
		if err != nil || decoded.Bounds().Dx() != c.width || decoded.Bounds().Dy() != c.height {
			t.Errorf("%s: saved image is %v, err %v", c.name, decoded.Bounds(), err)
			continue
		}
		if c.expectAlpha {
			_, _, _, a := decoded.At(0, 0).RGBA()
			if a == 0xffff {
				t.Errorf("%s: top-left pixel lost transparency (alpha=%d)", c.name, a)
			}
		}
	}

	// 同一张原图多次处理必须得到完全一致的字节和 key(预览与导入依赖此确定性), 且无损 WebP 精确保留透明通道
	for _, alpha := range []bool{false, true} {
		src := encode(t, 64, 64, "png", alpha)
		a, err := process(src, purposeSpec{maxSide: 512})
		if err != nil {
			t.Fatal(err)
		}
		b, err := process(src, purposeSpec{maxSide: 512})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a.data, b.data) {
			t.Errorf("process(alpha=%v) is not deterministic", alpha)
		}
		if alpha {
			decoded, _, err := image.Decode(bytes.NewReader(a.data))
			if err != nil {
				t.Fatalf("decode lossless webp: %v", err)
			}
			if _, _, _, pxA := decoded.At(0, 0).RGBA(); pxA != 0 {
				t.Errorf("lossless webp altered transparent pixel alpha: got %d, want 0", pxA)
			}
		}
	}
}

func TestProcessInvalid(t *testing.T) {
	if _, err := process([]byte("not an image"), purposeSpec{maxSide: 512}); fault.KindOf(err) != fault.KindInvalid {
		t.Errorf("garbage: got %v", err)
	}
	truncatedPNG := encode(t, 100, 100, "png", false)
	if _, err := process(truncatedPNG[:len(truncatedPNG)/2], purposeSpec{maxSide: 512}); fault.KindOf(err) != fault.KindInvalid {
		t.Errorf("truncated png: got %v", err)
	}
	truncatedWebP := encode(t, 100, 100, "webp", true)
	if _, err := process(truncatedWebP[:len(truncatedWebP)/2], purposeSpec{maxSide: 512}); fault.KindOf(err) != fault.KindInvalid {
		t.Errorf("truncated webp: got %v", err)
	}
}

func TestIsStoredKey(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name    string
		purpose string
		key     string
		want    bool
	}{
		{"webp", "item", "item/01/" + hash + ".webp", true},
		{"jpg", "venue", "venue/01/" + hash + ".jpg", true},
		{"legacy png rejected", "item", "item/01/" + hash + ".png", false},
		{"wrong purpose", "shop", "item/01/" + hash + ".webp", false},
		{"wrong prefix", "item", "item/02/" + hash + ".webp", false},
		{"extra suffix", "item", "item/01/" + hash + ".webp.bak", false},
	}
	for _, c := range cases {
		if got := isStoredKey(c.purpose, c.key, hash); got != c.want {
			t.Errorf("%s: isStoredKey = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOrientation(t *testing.T) {
	plain := encode(t, 8, 8, "jpeg", false)
	if got := jpegOrientation(plain); got != 1 {
		t.Errorf("no exif: got %d", got)
	}
	for o := uint16(1); o <= 8; o++ {
		if got := jpegOrientation(withOrientation(plain, o)); got != int(o) {
			t.Errorf("orientation %d: got %d", o, got)
		}
	}
	if got := jpegOrientation(withOrientation(plain, 9)); got != 1 {
		t.Errorf("invalid orientation: got %d", got)
	}

	// 2×1 的图片顺时针旋转 90 度后左边的像素在上面
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	src.Set(0, 0, color.NRGBA{R: 255, A: 255})
	src.Set(1, 0, color.NRGBA{B: 255, A: 255})
	dst := applyOrientation(src, 6)
	if b := dst.Bounds(); b.Dx() != 1 || b.Dy() != 2 {
		t.Fatalf("rotated size %v", b)
	}
	if r, _, _, _ := dst.At(0, 0).RGBA(); r == 0 {
		t.Errorf("rotated top pixel is not red")
	}
}

func TestCropSquare(t *testing.T) {
	// 3×1 的图片裁出中间的像素
	src := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	src.Set(1, 0, color.NRGBA{G: 255, A: 255})
	dst := cropSquare(src)
	if b := dst.Bounds(); b.Dx() != 1 || b.Dy() != 1 {
		t.Fatalf("cropped size %v", b)
	}
	if _, g, _, _ := dst.At(dst.Bounds().Min.X, 0).RGBA(); g == 0 {
		t.Errorf("cropped pixel is not the middle one")
	}
}
