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

package optionsapi

import (
	"net/http"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/options"
	"github.com/NuoXianTech/blindcrate/internal/apps/reply"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/gin-gonic/gin"
)

// Admin
// @Tags admin
// @Summary 搜索或批量回显资源选项
// @Accept json
// @Produce json
// @Param source path string true "资源来源"
// @Param query body options.Query true "分页检索或按值查询"
// @Success 200 {object} reply.Response{data=options.Page[options.Code]}
// @Failure 400,401,403,404,500 {object} reply.Response
// @Router /api/v1/admin/options/{source}/query [post]
func Admin(c *gin.Context) {
	query(c, false)
}

// Player
// @Tags agent
// @Summary 搜索或批量回显智能体允许的地图
// @Accept json
// @Produce json
// @Param source path string true "资源来源" Enums(venue)
// @Param query body options.Query true "分页检索或按值查询"
// @Success 200 {object} reply.Response{data=options.Page[options.Code]}
// @Failure 400,401,404,500 {object} reply.Response
// @Router /api/v1/options/{source}/query [post]
func Player(c *gin.Context) {
	if c.Param("source") != "venue" {
		reply.Error(c, http.StatusNotFound, "资源来源不存在")
		return
	}
	query(c, true)
}

func query(c *gin.Context, player bool) {
	var q options.Query
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if !reply.JSON(c, &q) {
		return
	}
	tx := db.DB(c.Request.Context())
	visible := func(options.Choice) bool { return true }
	if player {
		cfg, err := settings.Agent.Load(tx)
		if err != nil {
			reply.Fail(c, err, "[Options] load permissions")
			return
		}
		visible = func(item options.Choice) bool {
			return cfg.Enabled && !item.Disabled && agent.AllowsVenue(cfg, string(item.Value))
		}
	}
	result, err := options.Default.Query(tx, c.Param("source"), q, visible)
	if err != nil {
		reply.Fail(c, err, "[Options] query")
		return
	}
	reply.OK(c, result)
}
