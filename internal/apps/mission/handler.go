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

package mission

import (
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/reply"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/gin-gonic/gin"
)

// ListMissions
// @Tags mission
// @Summary 获取任务
// @Description 启用的任务按每日、每周、成就分组, 每项带当前周期的进度和领取情况; 不满足任务条件的也返回, 见 requirements
// @Produce json
// @Success 200 {object} reply.Response{data=MissionsData}
// @Failure 401 {object} reply.Response
// @Failure 403 {object} reply.Response
// @Failure 500 {object} reply.Response
// @Router /api/v1/missions [get]
func ListMissions(c *gin.Context) {
	ctx := c.Request.Context()
	user := auth.CurrentUser(c)
	data, err := QueryMissions(ctx, user.ID)
	if err != nil {
		reply.Fail(c, err, "[ListMissions] query failed")
		return
	}
	reply.OK(c, data)
}

// ClaimMission
// @Tags mission
// @Summary 领取任务奖励
// @Description 进度达到目标且满足任务条件时领取当前周期的奖励; 已下架的物品按回收价折成货币发放。不满足条件或奖励暂时无法发放时返回 403
// @Produce json
// @Param code path string true "mission code"
// @Param X-Captcha-Token header string false "人机验证令牌, 该场景开启人机验证时必填"
// @Success 200 {object} reply.Response{data=ClaimResult}
// @Failure 400 {object} reply.Response
// @Failure 401 {object} reply.Response
// @Failure 403 {object} reply.Response
// @Failure 404 {object} reply.Response
// @Failure 409 {object} reply.Response
// @Failure 500 {object} reply.Response
// @Router /api/v1/missions/{code}/claim [post]
func ClaimMission(c *gin.Context) {
	ctx := c.Request.Context()
	code := c.Param("code")
	user := auth.CurrentUser(c)
	result, err := Claim(ctx, user.ID, code)
	if err != nil {
		reply.Fail(c, err, "[ClaimMission] claim failed")
		return
	}
	logger.InfoF(ctx, "[ClaimMission] %d claimed mission %s", user.ID, code)
	reply.OK(c, result)
}

// ClaimAllMissions
// @Tags mission
// @Summary 一键领取全部可领任务奖励
// @Description 一次领取当前周期内全部已完成且满足条件的任务奖励; 该场景开启人机验证时只需验证一次
// @Produce json
// @Param X-Captcha-Token header string false "人机验证令牌, 该场景开启人机验证时必填"
// @Success 200 {object} reply.Response{data=ClaimAllResult}
// @Failure 400 {object} reply.Response
// @Failure 401 {object} reply.Response
// @Failure 403 {object} reply.Response
// @Failure 409 {object} reply.Response
// @Failure 500 {object} reply.Response
// @Router /api/v1/missions/claim-all [post]
func ClaimAllMissions(c *gin.Context) {
	ctx := c.Request.Context()
	user := auth.CurrentUser(c)
	result, err := ClaimAll(ctx, user.ID)
	if err != nil {
		reply.Fail(c, err, "[ClaimAllMissions] claim all failed")
		return
	}
	logger.InfoF(ctx, "[ClaimAllMissions] %d claimed %d missions", user.ID, result.ClaimedCount)
	reply.OK(c, result)
}
