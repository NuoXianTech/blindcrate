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
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
)

const Disabled = "智能体接入未开启"
const InvalidToken = "智能体密钥无效或已过期"

type Token struct {
	Paused     bool       `gorm:"not null;default:false" json:"paused"`
	Revision   int64      `gorm:"not null;default:1" json:"revision"`
	Limits     Limits     `gorm:"type:jsonb;serializer:json;not null" json:"limits"`
	ID         uint64     `gorm:"primaryKey" json:"id"`
	UserID     uint64     `gorm:"not null;index:idx_agent_tokens_user" json:"-"`
	Name       string     `gorm:"size:48;not null" json:"name"`
	TokenHash  []byte     `gorm:"not null;uniqueIndex:uniq_agent_tokens_hash" json:"-"`
	Device     string     `gorm:"type:char(32);not null" json:"-"`
	UseItems   bool       `gorm:"not null;default:false" json:"use_items"`
	Ranked     bool       `gorm:"not null;default:false" json:"ranked"`
	ExpiresAt  time.Time  `gorm:"not null" json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `gorm:"not null;default:now()" json:"created_at"`
}

func (Token) TableName() string { return "agent_tokens" }

func (t Token) Allows(cfg *settings.AgentSettings, mode string) bool {
	return !t.Paused && AllowsMode(cfg, mode) && (mode != "ranked" || t.Ranked) && (mode != "pve" || !t.Limits.DisablePVE)
}

func AllowsMode(cfg *settings.AgentSettings, mode string) bool {
	if !cfg.Enabled {
		return false
	}
	switch mode {
	case "pve":
		return cfg.PVE
	case "ranked":
		return cfg.Ranked
	}
	return false
}

func AllowsVenue(cfg *settings.AgentSettings, code string) bool {
	return cfg.Venues.Allows(options.Code(code))
}

func (l Limits) validateVenues(tx *gorm.DB, cfg *settings.AgentSettings) error {
	for _, v := range l.Venues.Values() {
		if !cfg.Venues.Allows(v) {
			return fault.Invalid("选择的地图不在管理员授权范围内")
		}
	}
	return l.Venues.Validate(&options.Default, tx, "venue")
}

func validateSelection[K options.Key](tx *gorm.DB, source string, values []K) error {
	if len(values) == 0 {
		return nil
	}
	scope, err := options.NewScope(options.Include, values)
	if err != nil {
		return fault.Invalid("资源标识无效或重复")
	}
	return scope.Validate(&options.Default, tx, source)
}

func newSecret() (string, []byte) {
	var b [32]byte
	rand.Read(b[:])
	raw := "bc_" + base64.RawURLEncoding.EncodeToString(b[:])
	hash := sha256.Sum256([]byte(raw))
	return raw, hash[:]
}

func (t *Token) validate(q *gorm.DB) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || !t.Limits.valid() || !t.UseItems && len(t.Limits.Items) > 0 {
		return fault.Invalid(fault.InvalidParams)
	}
	cfg, err := settings.Agent.Load(q)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return fault.Forbidden(Disabled)
	}
	if t.Ranked && !cfg.Ranked {
		return fault.Forbidden("未开放智能体排位")
	}
	if err := t.Limits.validateAutomation(cfg, t.Ranked); err != nil {
		return err
	}
	if err := t.Limits.validateVenues(q, cfg); err != nil {
		return err
	}
	currencies := make([]options.Code, 0, len(t.Limits.DailySpend))
	for code := range t.Limits.DailySpend {
		currencies = append(currencies, options.Code(code))
	}
	if err := validateSelection(q, "currency", currencies); err != nil {
		return err
	}
	items := make([]options.ID, len(t.Limits.Items))
	for i, id := range t.Limits.Items {
		items[i] = options.ID(id)
	}
	if err := validateSelection(q, "match_item", items); err != nil {
		return err
	}
	return nil
}

func Issue(tx *gorm.DB, t *Token) (string, error) {
	raw, hash := newSecret()
	t.TokenHash = hash
	err := tx.Transaction(func(q *gorm.DB) error {
		if err := db.Lock(q, fmt.Sprintf("agent_keys:%d", t.UserID)); err != nil {
			return err
		}
		if err := t.validate(q); err != nil {
			return err
		}
		if err := q.Where("user_id = ? AND expires_at <= ?", t.UserID, time.Now()).Delete(&Token{}).Error; err != nil {
			return err
		}
		var n int64
		if err := q.Model(&Token{}).Where("user_id = ?", t.UserID).Count(&n).Error; err != nil {
			return err
		}
		if n >= 10 {
			return fault.Conflict("最多同时保留 10 个密钥")
		}
		return q.Create(t).Error
	})
	if err != nil {
		return "", err
	}
	return raw, nil
}

// Active 重新检查密钥和账号，排队和长轮询期间也可能被撤销或封禁。
func Active(tx *gorm.DB, id, userID uint64) (*Token, error) {
	return lookup(tx.Clauses(clause.Locking{Strength: "SHARE", Table: clause.Table{Name: "agent_tokens"}}).Where("agent_tokens.id = ? AND agent_tokens.user_id = ?", id, userID))
}

func lookup(q *gorm.DB) (*Token, error) {
	var t Token
	err := q.Joins("JOIN users u ON u.id = agent_tokens.user_id").
		Where("NOT agent_tokens.paused AND agent_tokens.expires_at > NOW() AND NOT u.is_disabled AND (u.banned_until IS NULL OR u.banned_until <= NOW())").
		Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fault.Unauthenticated(InvalidToken)
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func Authenticate(tx *gorm.DB, raw string) (*Token, error) {
	if len(raw) != 46 || !strings.HasPrefix(raw, "bc_") {
		return nil, fault.Unauthenticated(InvalidToken)
	}
	hash := sha256.Sum256([]byte(raw))
	t, err := lookup(tx.Where("agent_tokens.token_hash = ?", hash[:]))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= time.Minute {
		if err := tx.Model(t).Update("last_used_at", now).Error; err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (l Limits) validateAutomation(cfg *settings.AgentSettings, ranked bool) error {
	if l.Checkin && !cfg.Checkin || l.ClaimMail && !cfg.ClaimMail ||
		l.ClaimMissions && !cfg.ClaimMissions || l.BuyShop && !cfg.BuyShop || l.SellCollectibles && !cfg.SellCollectibles {
		return fault.Forbidden("管理员未开放所选的智能体权限")
	}
	if l.DisablePVE && !ranked && !l.Checkin && !l.ClaimMail && !l.ClaimMissions && !l.BuyShop && !l.SellCollectibles {
		return fault.Invalid("请至少选择一项智能体权限")
	}
	return nil
}
