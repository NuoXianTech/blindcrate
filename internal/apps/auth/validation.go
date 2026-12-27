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
	"regexp"
	"unicode/utf8"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/storage"
)

// usernamePattern 用户名只允许字母、数字和下划线
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,32}$`)

// validateUsername 校验用户名格式
func validateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return fault.Invalid(UsernameInvalid)
	}
	return nil
}

// validatePassword 校验密码长度, bcrypt 最多只处理 72 字节
func validatePassword(password string) error {
	if len(password) < 8 || len(password) > 72 {
		return fault.Invalid(PasswordInvalid)
	}
	return nil
}

// validateNickname 昵称去掉首尾空白后需为 1-32 个字符
func validateNickname(nickname string) error {
	n := utf8.RuneCountInString(nickname)
	if n < 1 || n > 32 {
		return fault.Invalid(NicknameInvalid)
	}
	return nil
}

// validateAvatarURL 头像地址允许为空(清除头像), 否则必须是 http(s) 链接或上传的图片, 见 storage.ValidURL
func validateAvatarURL(avatarURL string) error {
	if avatarURL == "" {
		return nil
	}
	if len(avatarURL) > 1024 || !storage.ValidURL(avatarURL) {
		return fault.Invalid(AvatarURLInvalid)
	}
	return nil
}
