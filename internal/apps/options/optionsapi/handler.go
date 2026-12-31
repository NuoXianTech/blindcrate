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
	query(c, c.Param("source"), func(options.Choice) bool { return true })
}

// Player
// @Tags venue
// @Summary 查询智能体授权资源或个人战绩地图
// @Accept json
// @Produce json
// @Param source path string true "资源来源" Enums(venue,history_venue,currency,match_item)
// @Param query body options.Query true "分页检索或按值查询"
// @Success 200 {object} reply.Response{data=options.Page[options.Code]}
// @Failure 400,401,404,500 {object} reply.Response
// @Router /api/v1/options/{source}/query [post]
func Player(c *gin.Context) {
	switch c.Param("source") {
	case "history_venue":
		query(c, "venue", historyVenue)
	case "venue", "currency", "match_item":
		cfg, err := settings.Agent.Load(db.DB(c.Request.Context()))
		if err != nil {
			reply.Fail(c, err, "[Options] load permissions")
			return
		}
		source := c.Param("source")
		query(c, source, agentFilter(cfg, source))
	default:
		reply.Error(c, http.StatusNotFound, "资源来源不存在")
	}
}

func agentFilter(cfg *settings.AgentSettings, source string) func(options.Choice) bool {
	return func(item options.Choice) bool {
		if !cfg.Enabled || item.Disabled {
			return false
		}
		switch source {
		case "venue":
			return agent.AllowsVenue(cfg, string(item.Value))
		case "currency", "match_item":
			return true
		default:
			return false
		}
	}
}

// 个人战绩沿用大厅已启用的地图，不受智能体开关和授权范围影响。
func historyVenue(item options.Choice) bool { return !item.Disabled }

func query(c *gin.Context, source string, visible func(options.Choice) bool) {
	var q options.Query
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if !reply.JSON(c, &q) {
		return
	}
	tx := db.DB(c.Request.Context())
	result, err := options.Default.Query(tx, source, q, visible)
	if err != nil {
		reply.Fail(c, err, "[Options] query")
		return
	}
	reply.OK(c, result)
}
