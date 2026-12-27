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
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
)

// emailCodeKey 用户邮箱验证码的 key
func emailCodeKey(userID uint64) string {
	return emailCodeKeyPrefix + strconv.FormatUint(userID, 10)
}

// emailCodeCooldownKey 用户邮箱验证码发送冷却的 key
func emailCodeCooldownKey(userID uint64) string {
	return emailCodeCooldownKeyPrefix + strconv.FormatUint(userID, 10)
}

// registerCodeKey 注册验证码的 key, email 为规范化后的邮箱
func registerCodeKey(email string) string {
	return registerCodeKeyPrefix + email
}

// registerCodeCooldownKey 注册验证码发送冷却的 key
func registerCodeCooldownKey(email string) string {
	return registerCodeCooldownKeyPrefix + email
}

// generateEmailCode 生成 6 位数字验证码
func generateEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
