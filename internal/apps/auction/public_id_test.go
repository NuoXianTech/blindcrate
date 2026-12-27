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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/gin-gonic/gin"
)

func TestPlayerRoutesRejectInvalidMatchIDs(t *testing.T) {
	r := gin.New()
	r.GET("/matches/:id", match.GetMatch)
	r.GET("/auctions/:match_id", GetAuction)
	r.GET("/auctions/:match_id/items", ListUsableItems)
	for _, id := range []string{"42", "dec0c9c0-769f-4a73-a03d-d909f6d2c8a4", "3sDJwHafSnOgPdkJ9tLIpB"} {
		for _, path := range []string{"/matches/" + id, "/auctions/" + id, "/auctions/" + id + "/items"} {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: got %d", path, rec.Code)
			}
		}
	}
}

func TestAuctionMessageMatchIDs(t *testing.T) {
	for _, id := range []string{`42`, `"42"`, `null`, `""`, `"3sDJwHafSnOgPdkJ9tLIpB"`, `[1,2,3]`} {
		msg := json.RawMessage(`{"match_id":` + id + `,"round":1,"item_id":1,"amount":0}`)
		if _, err := handleBid(t.Context(), nil, msg); err == nil || err.Error() != fault.InvalidParams {
			t.Errorf("bid %s: %v", msg, err)
		}
		if _, err := handleUse(t.Context(), nil, msg); err == nil || err.Error() != fault.InvalidParams {
			t.Errorf("use %s: %v", msg, err)
		}
	}
	const id = "3sDJwHafSnOgPdkJ9tLIpA"
	data := []byte(`{"match_id":"` + id + `","round":1,"item_id":1,"amount":0}`)
	var bid BidRequest
	var use UseRequest
	if err := json.Unmarshal(data, &bid); err != nil || bid.MatchID.String() != id {
		t.Fatalf("bid: %+v, %v", bid, err)
	}
	if err := json.Unmarshal(data, &use); err != nil || use.MatchID != bid.MatchID {
		t.Fatalf("use: %+v, %v", use, err)
	}
}
