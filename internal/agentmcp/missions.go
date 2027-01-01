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

package agentmcp

import (
	"context"
	"strconv"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/agent"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission"
	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/captcha"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"gorm.io/gorm"
)

const manualMission = "领取任务需要人机验证，请玩家在游戏内领取"

type missionInfo struct {
	Code      string        `json:"code"`
	Name      string        `json:"name"`
	Cycle     string        `json:"cycle"`
	ResetsAt  *time.Time    `json:"resets_at,omitempty"`
	Progress  int64         `json:"progress"`
	Target    int64         `json:"target"`
	Currency  string        `json:"currency,omitempty"`
	Decimals  int16         `json:"decimals"`
	Eligible  bool          `json:"eligible"`
	Claimed   bool          `json:"claimed"`
	Claimable bool          `json:"claimable"`
	Reward    []reward.Line `json:"reward"`
}
type missionList struct {
	ClaimBlocked *failure      `json:"claim_blocked,omitempty" jsonschema:"智能体无法领取的原因，claimable 仍表示玩家可领状态"`
	Missions     []missionInfo `json:"missions"`
	Claimable    int           `json:"claimable"`
}
type missionInput struct {
	Code string `json:"code"`
}

func (c caller) allowMissions() error {
	if !c.token.Capabilities(c.cfg).ClaimMissions {
		return fault.Forbidden("未授权领取任务奖励")
	}
	return nil
}

func listMissions(ctx context.Context, c caller, _ struct{}) (missionList, error) {
	if err := c.allowMissions(); err != nil {
		return missionList{}, err
	}
	data, err := mission.QueryMissions(ctx, c.token.UserID)
	if err != nil {
		return missionList{}, err
	}
	policy, err := settings.Captcha.Load(db.DB(ctx))
	if err != nil {
		return missionList{}, err
	}
	out := missionList{Missions: []missionInfo{}, Claimable: data.Claimable}
	if captcha.RequiresHuman(policy, captcha.SceneMission) {
		out.ClaimBlocked = blockedBy(fault.Forbidden(manualMission))
	}
	for _, group := range data.Groups {
		for _, m := range group.Missions {
			out.Missions = append(out.Missions, missionInfo{Code: m.Code, Name: m.Name, Cycle: m.Cycle, ResetsAt: group.ResetsAt,
				Progress: m.Progress, Target: m.Target, Currency: m.Currency, Decimals: m.Decimals, Eligible: m.Eligible, Claimed: m.Claimed, Claimable: m.Claimable, Reward: m.Reward})
		}
	}
	return out, nil
}

func (c caller) guardMission(tx *gorm.DB) error {
	token, err := agent.Active(tx, c.token.ID, c.token.UserID)
	if err != nil {
		return err
	}
	cfg, err := settings.Agent.Load(tx)
	if err != nil {
		return err
	}
	c.token, c.cfg = token, cfg
	if err := c.allowMissions(); err != nil {
		return err
	}
	policy, err := settings.Captcha.Load(tx)
	if err != nil {
		return err
	}
	if captcha.RequiresHuman(policy, captcha.SceneMission) {
		return fault.Forbidden(manualMission)
	}
	return nil
}

func claimMission(ctx context.Context, c caller, in missionInput) (*mission.ClaimResult, error) {
	if err := c.allowMissions(); err != nil {
		return nil, err
	}
	if !mission.ValidCode(in.Code) {
		return nil, fault.Invalid(mission.CodeInvalid)
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("mission:claim", c.token.UserID), ratelimit.PerMinute(60)); !ok {
		return nil, fault.TooFrequent("领取任务过于频繁")
	}
	return mission.ClaimGuarded(ctx, c.token.UserID, in.Code, c.guardMission)
}

func claimAllMissions(ctx context.Context, c caller, _ struct{}) (*mission.ClaimAllResult, error) {
	if err := c.allowMissions(); err != nil {
		return nil, err
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("mission:claim_all", c.token.UserID), ratelimit.PerMinute(30)); !ok {
		return nil, fault.TooFrequent("领取任务过于频繁")
	}
	return mission.ClaimAllGuarded(ctx, c.token.UserID, c.guardMission)
}

func missionAudit(in missionInput, out *mission.ClaimResult) map[string]string {
	fields := map[string]string{}
	if mission.ValidCode(in.Code) {
		addIdentifier(fields, "mission_code", in.Code)
	}
	if out != nil {
		fields["claimed_count"] = "1"
		fields["rewards_received"] = assetSummary(out.Received)
	}
	return fields
}

func allMissionsAudit(_ struct{}, out *mission.ClaimAllResult) map[string]string {
	fields := map[string]string{}
	if out != nil {
		fields["claimed_count"] = strconv.Itoa(out.ClaimedCount)
		fields["rewards_received"] = assetSummary(out.Received)
	}
	return fields
}
