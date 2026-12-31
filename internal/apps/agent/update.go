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

package agent

import (
	"errors"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"gorm.io/gorm"
)

// Permissions 只允许玩家编辑这些字段，不接受所有者、密钥、设备和过期时间。
type Permissions struct {
	Name     string `json:"name" binding:"required,max=48"`
	Ranked   bool   `json:"ranked"`
	UseItems bool   `json:"use_items"`
	Limits   Limits `json:"limits" binding:"required"`
}

// UpdateRequest 权限整体替换与暂停状态变更互斥，编辑不会自动恢复密钥。
type UpdateRequest struct {
	Revision    int64        `json:"revision" binding:"min=1"`
	Permissions *Permissions `json:"permissions,omitempty"`
	Paused      *bool        `json:"paused,omitempty"`
}

func Owned(tx *gorm.DB, userID, id uint64) (Token, error) {
	var t Token
	err := tx.Where("id = ? AND user_id = ? AND expires_at > NOW()", id, userID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Token{}, fault.NotFound("密钥不存在或已过期")
	}
	return t, err
}

func (t Token) Permissions() Permissions {
	return Permissions{Name: t.Name, Ranked: t.Ranked, UseItems: t.UseItems, Limits: t.Limits}
}

const stalePermissions = "密钥已变更，请重新加载后再操作"

func (t Token) Apply(req UpdateRequest) (Token, error) {
	if (req.Permissions == nil) == (req.Paused == nil) || req.Revision < 1 {
		return Token{}, fault.Invalid(fault.InvalidParams)
	}
	if req.Revision != t.Revision {
		return Token{}, fault.Conflict(stalePermissions)
	}
	if p := req.Permissions; p != nil {
		t.Name, t.Ranked, t.UseItems, t.Limits = strings.TrimSpace(p.Name), p.Ranked, p.UseItems, p.Limits
	} else {
		if t.Paused == *req.Paused {
			return Token{}, fault.Conflict("密钥已处于该状态")
		}
		t.Paused = *req.Paused
	}
	t.Revision++
	return t, nil
}

// Update 使用与验证码验证相同的密钥快照。并发修改、撤销或到期时拒绝覆盖。
func Update(tx *gorm.DB, old, next Token) error {
	return tx.Transaction(func(q *gorm.DB) error {
		columns := []string{"revision", "paused"}
		editing := old.Paused == next.Paused
		if editing {
			columns = append(columns, "name", "ranked", "use_items", "limits")
		}
		// 管理员关闭接入或原有资源失效时，仍允许立即暂停。
		if editing || !next.Paused {
			if err := next.validate(q); err != nil {
				return err
			}
		}
		res := q.Model(&Token{}).Where("id = ? AND user_id = ? AND revision = ? AND expires_at > NOW()", old.ID, old.UserID, old.Revision).Select(columns).Updates(&next)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return fault.Conflict(stalePermissions)
		}
		return nil
	})
}
