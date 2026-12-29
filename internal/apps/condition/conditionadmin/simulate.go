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

package conditionadmin

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/engine"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/reply"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type SimulationRequest struct {
	Scene      string                     `json:"scene" binding:"required,oneof=venue.entry shop.purchase mission.claim redeem.use mailbox.receive"`
	Expression json.RawMessage            `json:"expression" binding:"required" swaggertype:"object"`
	Values     map[string]json.RawMessage `json:"values" binding:"omitempty,max=256" swaggertype:"object"`
	UserID     string                     `json:"user_id" binding:"omitempty,max=19"`
}

// Simulate
// @Tags admin
// @Summary 检查条件草稿，传入各叶子的模拟值或指定玩家
// @Description expression 直接传分组或单个条件。手填当前值用 values，指定玩家用字符串 user_id，两者仅选一项。
// @Description values 以叶子的 JSON Pointer 为键，根叶子用空字符串，第一项用 /children/0。相同事实和参数的值须一致。
// @Description 金额按最小单位，胜率按基点，超出 JavaScript 安全整数范围的整数使用十进制字符串。
// @Param body body SimulationRequest true "检查参数"
// @Success 200 {object} reply.Response{data=engine.Report}
// @Failure 400,401,403,404,500 {object} reply.Response
// @Router /api/v1/admin/conditions/simulate [post]
func Simulate(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4*engine.MaxBytes)
	var req SimulationRequest
	if !reply.JSON(c, &req) {
		return
	}
	report, err := req.evaluate(db.DB(c.Request.Context()))
	if err != nil {
		reply.Fail(c, err, "[Simulate] evaluation failed")
		return
	}
	reply.OK(c, report)
}

func (req SimulationRequest) evaluate(tx *gorm.DB) (*engine.Report, error) {
	if (req.UserID == "") == (req.Values == nil) {
		return nil, fault.Invalid("请选择手动模拟或指定玩家")
	}
	expr, err := engine.Parse(req.Expression)
	if err != nil {
		return nil, err
	}
	plan, err := condition.Facts.Compile(expr, req.Scene)
	if err != nil {
		return nil, err
	}
	if err := plan.ValidateReferences(tx); err != nil {
		return nil, err
	}
	if req.Values != nil {
		return plan.Simulate(req.Values)
	}
	id, err := strconv.ParseUint(req.UserID, 10, 63)
	if err != nil || id == 0 {
		return nil, fault.Invalid("玩家 ID 无效")
	}
	var report *engine.Report
	err = tx.Transaction(func(snapshot *gorm.DB) error {
		var n int64
		if err := snapshot.Model(&auth.User{}).Where("id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return fault.NotFound("玩家不存在")
		}
		session := condition.Providers.NewSession(engine.Request{Tx: snapshot, UserID: id, Now: time.Now()})
		result, err := session.Trace(plan)
		if err != nil {
			return err
		}
		report = result
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	return report, nil
}
