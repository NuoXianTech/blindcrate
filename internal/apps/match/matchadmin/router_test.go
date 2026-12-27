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

package matchadmin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin/binding"
)

func TestListMatchesPublicID(t *testing.T) {
	const id = "RB4EUGFrQWKRgjT_rIwvhQ"
	bind := func(filter string) (ListMatchesRequest, error) {
		r := httptest.NewRequest(http.MethodGet, "/?current=1&size=20&user_id=42"+filter, nil)
		var req ListMatchesRequest
		err := binding.Query.Bind(r, &req)
		return req, err
	}
	if req, err := bind(""); err != nil || req.PublicID != nil {
		t.Fatalf("no filter: %+v, %v", req, err)
	}
	req, err := bind("&public_id=" + id)
	if err != nil || req.PublicID == nil || req.PublicID.String() != id || req.UserID == nil || *req.UserID != 42 {
		t.Fatalf("combined filters: %+v, %v", req, err)
	}
	for _, invalid := range []string{"", "42", id[:21] + "R", "dec0c9c0-769f-4a73-a03d-d909f6d2c8a4"} {
		if _, err := bind("&public_id=" + invalid); err == nil {
			t.Errorf("accepted invalid public_id %q", invalid)
		}
	}
}
