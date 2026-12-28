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

package pack

import (
	"archive/zip"
	"bytes"
	"context"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"strings"
	"testing"
)

func TestPreviewReveal(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	const path = "audio/test.wav"
	w, err := zw.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Write([]byte("RIFF\x26\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x02\x00\x00\x00\x00\x00"))
	if err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	r := Run{ctx: context.Background(), pack: &pack{assets: map[string]*zip.File{path: zr.File[0]}}, dryRun: true, assets: map[string]*packAssetRef{}}
	url := path
	if reason, err := r.CompareAsset(upload.PurposeReveal, &url); err != nil || reason != "" || !upload.ValidRevealURL(url) {
		t.Fatal(reason, err, url)
	}
	if got, err := r.Asset(upload.PurposeReveal, path); err != nil || got != url || r.assets[upload.PurposeReveal+":"+path].ready {
		t.Fatal(got, err)
	}
}

func TestRevealAsset(t *testing.T) {
	key := "reveal/ab/ab" + strings.Repeat("c", 62) + ".wav"
	url := strings.TrimRight(config.Config.Storage.PublicURL, "/") + "/" + key
	path := packAsset(url)
	if path != "audio/"+key || !upload.ValidRevealURL(url) {
		t.Fatal(path)
	}
	if got, ok := assetKey(path); !ok || got != key {
		t.Fatal(got)
	}
	r := Run{pack: &pack{}, dryRun: true}
	for _, bad := range []string{path, "images/" + key, "https://example.com/file.wav"} {
		if _, err := r.Asset(upload.PurposeReveal, bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if got, err := r.Asset(upload.PurposeReveal, ""); err != nil || got != "" {
		t.Fatal(got, err)
	}
}

func TestSnakeCase(t *testing.T) {
	for in, want := range map[string]string{
		"Code":        "code",
		"SellPrice":   "sell_price",
		"ImageURL":    "image_url",
		"ID":          "id",
		"MinQuantity": "min_quantity",
		"URLPath":     "url_path",
	} {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenameScope(t *testing.T) {
	for _, c := range []struct{ scope, want string }{
		{"venue:dock", "venue:pier"},
		{"venue:dock:pve", "venue:pier:pve"},
		{"venue:dockyard", "venue:dockyard"},
		{"mode:ranked", "mode:ranked"},
		{"all", "all"},
	} {
		if got := RenameScope(c.scope, "dock", "pier"); got != c.want {
			t.Errorf("RenameScope(%q) = %q, want %q", c.scope, got, c.want)
		}
	}
}
