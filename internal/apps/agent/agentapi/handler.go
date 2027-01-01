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

package agentapi

import (
	"archive/zip"
	"bytes"
	"net/http"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/agentmcp"
	"github.com/NuoXianTech/blindcrate/skills"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/reply"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/captcha"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/gin-gonic/gin"
)

const (
	actionCreate = "agent.create"
	actionUpdate = "agent.update"
	actionPause  = "agent.pause"
	actionResume = "agent.resume"
	actionRevoke = "agent.revoke"
)

func init() {
	audit.RegisterAction(actionCreate, "创建智能体密钥")
	audit.RegisterAction(actionUpdate, "修改智能体密钥权限")
	audit.RegisterAction(actionPause, "暂停智能体密钥")
	audit.RegisterAction(actionResume, "恢复智能体密钥")
	audit.RegisterAction(actionRevoke, "撤销智能体密钥")
}

// AccessSettings 不返回管理员配置的地图编码，玩家可选范围由资源查询接口过滤。
type AccessSettings struct {
	CheckinRequiresCaptcha bool         `json:"checkin_requires_captcha"`
	MissionRequiresCaptcha bool         `json:"mission_requires_captcha"`
	ShopRequiresCaptcha    bool         `json:"shop_requires_captcha"`
	ClaimMissions          bool         `json:"claim_missions"`
	Checkin                bool         `json:"checkin"`
	ClaimMail              bool         `json:"claim_mail"`
	BuyShop                bool         `json:"buy_shop"`
	SellCollectibles       bool         `json:"sell_collectibles"`
	Enabled                bool         `json:"enabled"`
	PVE                    bool         `json:"pve"`
	Ranked                 bool         `json:"ranked"`
	DailyLimit             int          `json:"daily_limit"`
	VenueMode              options.Mode `json:"venue_mode"`
}

type Access struct {
	Version  string         `json:"version"`
	Settings AccessSettings `json:"settings"`
	Tokens   []agent.Token  `json:"tokens"`
}

type CreateRequest struct {
	Limits   agent.Limits `json:"limits"`
	Name     string       `json:"name" binding:"required,max=48"`
	Days     int          `json:"days" binding:"oneof=1 7 30 90"`
	Ranked   bool         `json:"ranked"`
	UseItems bool         `json:"use_items"`
}

type Created struct {
	Key   string      `json:"key"`
	Token agent.Token `json:"token"`
}

// List
// @Tags agent
// @Summary 查看智能体接入设置和自己未过期的密钥（含已暂停）
// @Success 200 {object} reply.Response{data=Access}
// @Router /api/v1/agent-tokens [get]
func List(c *gin.Context) {
	tx := db.DB(c.Request.Context())
	cfg, err := settings.Agent.Load(tx)
	if err != nil {
		reply.Fail(c, err, "[Agent] settings")
		return
	}
	policy, err := settings.Captcha.Load(tx)
	if err != nil {
		reply.Fail(c, err, "[Agent] captcha settings")
		return
	}
	var tokens []agent.Token
	if err := tx.Where("user_id = ? AND expires_at > NOW()", auth.CurrentUser(c).ID).Order("id DESC").Find(&tokens).Error; err != nil {
		reply.Fail(c, err, "[Agent] list")
		return
	}
	reply.OK(c, Access{
		Version: agentmcp.Version, Tokens: tokens,
		Settings: AccessSettings{
			CheckinRequiresCaptcha: captcha.RequiresHuman(policy, captcha.SceneCheckin),
			Checkin:                cfg.Checkin, ClaimMail: cfg.ClaimMail,
			MissionRequiresCaptcha: captcha.RequiresHuman(policy, captcha.SceneMission),
			ShopRequiresCaptcha:    captcha.RequiresHuman(policy, captcha.SceneShop),
			ClaimMissions:          cfg.ClaimMissions, BuyShop: cfg.BuyShop, SellCollectibles: cfg.SellCollectibles,
			Enabled: cfg.Enabled, PVE: cfg.PVE, Ranked: cfg.Ranked,
			DailyLimit: cfg.DailyLimit, VenueMode: cfg.Venues.Mode(),
		},
	})
}

// Create
// @Tags agent
// @Summary 创建智能体密钥，明文只返回一次
// @Accept json
// @Param request body CreateRequest true "密钥"
// @Param X-Captcha-Token header string false "匹配或排位验证"
// @Success 200 {object} reply.Response{data=Created}
// @Router /api/v1/agent-tokens [post]
func Create(c *gin.Context) {
	var req CreateRequest
	if !reply.JSON(c, &req) {
		return
	}
	if !verify(c, req.Ranked) {
		return
	}
	t := agent.Token{Limits: req.Limits, UserID: auth.CurrentUser(c).ID, Device: match.DeviceOf(c), Name: req.Name, Ranked: req.Ranked, UseItems: req.UseItems, ExpiresAt: time.Now().AddDate(0, 0, req.Days)}
	raw, err := agent.Issue(db.DB(c.Request.Context()), &t)
	if err != nil {
		reply.Fail(c, err, "[Agent] create")
		return
	}
	detail := permissionFields(t)
	detail["days"] = req.Days
	audit.Record(c, t.UserID, audit.ScopeUser, actionCreate, "agent_token", t.ID, detail)
	reply.OK(c, Created{Key: raw, Token: t})
}

func verify(c *gin.Context, ranked bool) bool {
	scene := captcha.SceneMatch
	if ranked {
		scene = captcha.SceneRanked
	}
	return captcha.Check(c, scene)
}

func clearQueue(c *gin.Context, uid, id uint64) {
	if db.Redis == nil {
		return
	}
	if err := match.ClearAgentQueue(c.Request.Context(), uid, id); err != nil {
		logger.ErrorF(c.Request.Context(), "[Agent] cancel queue for token %d: %v", id, err)
	}
}

// Update
// @Tags agent
// @Summary 修改自己的密钥权限或暂停、恢复密钥
// @Description 传入当前 revision，permissions 与 paused 二选一。提交完整权限不改变暂停状态、密钥及有效期。
// @Accept json
// @Param id path int true "密钥编号"
// @Param request body agent.UpdateRequest true "权限或状态"
// @Param X-Captcha-Token header string false "编辑和恢复时的匹配或排位验证"
// @Success 200 {object} reply.Response{data=agent.Token}
// @Failure 400,401,403,404,409,429 {object} reply.Response
// @Router /api/v1/agent-tokens/{id} [patch]
func Update(c *gin.Context) {
	id, ok := reply.ID(c, "id")
	if !ok {
		return
	}
	var req agent.UpdateRequest
	if !reply.JSON(c, &req) {
		return
	}
	uid := auth.CurrentUser(c).ID
	tx := db.DB(c.Request.Context())
	old, err := agent.Owned(tx, uid, id)
	if err != nil {
		reply.Fail(c, err, "[Agent] load token")
		return
	}
	next, err := old.Apply(req)
	if err != nil {
		reply.Fail(c, err, "[Agent] apply permissions")
		return
	}
	action := actionUpdate
	if req.Paused != nil {
		action = actionResume
		if next.Paused {
			action = actionPause
		}
	}
	if action != actionPause && !verify(c, next.Ranked) {
		return
	}
	if err := agent.Update(tx, old, next); err != nil {
		reply.Fail(c, err, "[Agent] update")
		return
	}
	if action != actionResume {
		clearQueue(c, uid, id)
	}
	detail := map[string]interface{}{"revision": next.Revision}
	if req.Permissions != nil {
		detail["changes"] = audit.Changes(permissionFields(old), permissionFields(next))
		detail["renamed"] = old.Name != next.Name
	}
	audit.Record(c, uid, audit.ScopeUser, action, "agent_token", id, detail)
	reply.OK(c, next)
}

func permissionFields(t agent.Token) map[string]interface{} {
	return map[string]interface{}{"ranked": t.Ranked, "use_items": t.UseItems, "limits": t.Limits}
}

// Revoke
// @Tags agent
// @Summary 撤销自己的智能体密钥
// @Param id path int true "密钥编号"
// @Success 200 {object} reply.Response
// @Router /api/v1/agent-tokens/{id} [delete]
func Revoke(c *gin.Context) {
	id, ok := reply.ID(c, "id")
	if !ok {
		return
	}
	uid := auth.CurrentUser(c).ID
	result := db.DB(c.Request.Context()).Where("id = ? AND user_id = ?", id, uid).Delete(&agent.Token{})
	if result.Error != nil {
		reply.Fail(c, result.Error, "[Agent] revoke")
		return
	}
	if result.RowsAffected > 0 {
		clearQueue(c, uid, id)
		audit.Record(c, uid, audit.ScopeUser, actionRevoke, "agent_token", id, nil)
	}
	reply.OK(c, nil)
}

// DownloadSkill
// @Tags agent
// @Summary 下载随当前服务发布的 Blindcrate Skill
// @Produce application/zip
// @Success 200 {file} file
// @Router /api/v1/agent-tokens/skill [get]
func DownloadSkill(c *gin.Context) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	if err := z.AddFS(skills.Files); err != nil {
		reply.Fail(c, err, "[Agent] package skill")
		return
	}
	if err := z.Close(); err != nil {
		reply.Fail(c, err, "[Agent] close skill")
		return
	}
	c.Header("Content-Disposition", `attachment; filename="blindcrate-skill.zip"`)
	c.Data(http.StatusOK, "application/zip", buf.Bytes())
}
