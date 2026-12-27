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

package match

import (
	"database/sql/driver"
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
)

// PublicID 由 PostgreSQL 生成的 UUIDv4。SQL 使用原生 UUID, 玩家端只接受无填充的 22 位 Base64URL。
type PublicID uuid.UUID

func (id *PublicID) Scan(src any) error {
	return (*uuid.UUID)(id).Scan(src)
}

func (id PublicID) Value() (driver.Value, error) {
	return uuid.UUID(id).Value()
}

func (id PublicID) String() string {
	return base64.RawURLEncoding.EncodeToString(id[:])
}

func (id PublicID) MarshalText() ([]byte, error) {
	return []byte(id.String()), nil
}

var errPublicID = errors.New("invalid match public ID")

func (id *PublicID) UnmarshalText(text []byte) error {
	if len(text) != 22 {
		return errPublicID
	}
	var decoded uuid.UUID
	n, err := base64.RawURLEncoding.Strict().Decode(decoded[:], text)
	if err != nil || n != len(decoded) || decoded.Version() != 4 || decoded.Variant() != uuid.RFC4122 {
		return errPublicID
	}
	*id = PublicID(decoded)
	return nil
}
