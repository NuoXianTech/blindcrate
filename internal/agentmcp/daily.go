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
	"math"
	"strconv"

	"github.com/NuoXianTech/blindcrate/internal/apps/checkin"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/captcha"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"gorm.io/gorm"
)

const manualCheckin = "签到需要人机验证，请玩家在游戏内签到"

type checkinStatus struct {
	checkin.StatusView
	ClaimBlocked *failure `json:"claim_blocked,omitempty"`
}

func (c caller) allowCheckin() error {
	if !c.token.Capabilities(c.cfg).Checkin {
		return fault.Forbidden("未授权每日签到")
	}
	return nil
}

func checkinPolicy(tx *gorm.DB) error {
	policy, err := settings.Captcha.Load(tx)
	if err != nil {
		return err
	}
	if captcha.RequiresHuman(policy, captcha.SceneCheckin) {
		return fault.Forbidden(manualCheckin)
	}
	return nil
}

func getCheckin(ctx context.Context, c caller, _ struct{}) (checkinStatus, error) {
	if err := c.allowCheckin(); err != nil {
		return checkinStatus{}, err
	}
	status, err := checkin.QueryStatus(ctx, c.token.UserID)
	if err != nil {
		return checkinStatus{}, err
	}
	out := checkinStatus{StatusView: *status}
	if err := checkinPolicy(db.DB(ctx)); err != nil {
		if fault.KindOf(err) != fault.KindForbidden {
			return checkinStatus{}, err
		}
		out.ClaimBlocked = blockedBy(err)
	}
	return out, nil
}

func doCheckin(ctx context.Context, c caller, _ struct{}) (*checkin.CheckinResult, error) {
	if err := c.allowCheckin(); err != nil {
		return nil, err
	}
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("checkin", c.token.UserID), ratelimit.PerMinute(30)); !ok {
		return nil, fault.TooFrequent("签到过于频繁")
	}
	return checkin.CheckinGuarded(ctx, c.token.UserID, func(tx *gorm.DB) error {
		if err := c.refresh(tx); err != nil {
			return err
		}
		if err := c.allowCheckin(); err != nil {
			return err
		}
		return checkinPolicy(tx)
	})
}

func checkinAudit(_ struct{}, out *checkin.CheckinResult) map[string]string {
	fields := map[string]string{}
	if out != nil {
		fields["checkin_day"] = strconv.Itoa(int(out.Day))
		fields["streak"] = strconv.Itoa(int(out.Streak))
		fields["rewards_received"] = assetSummary(out.Received)
	}
	return fields
}

type mailPage struct {
	AfterID uint64 `json:"after_id,omitempty"`
}
type mailRewards struct {
	Mails []mailbox.PendingReward `json:"mails"`
}
type mailInput struct {
	ID uint64 `json:"mail_id"`
}

func (c caller) allowMail() error {
	if !c.token.Capabilities(c.cfg).ClaimMail {
		return fault.Forbidden("未授权领取邮件奖励")
	}
	return nil
}

func listMailRewards(ctx context.Context, c caller, in mailPage) (mailRewards, error) {
	if err := c.allowMail(); err != nil {
		return mailRewards{}, err
	}
	if in.AfterID > math.MaxInt64 {
		return mailRewards{}, fault.Invalid("邮件编号无效")
	}
	mails, err := mailbox.PendingRewards(ctx, c.token.UserID, in.AfterID)
	return mailRewards{Mails: mails}, err
}

func (c caller) guardMail(tx *gorm.DB) error {
	if err := c.refresh(tx); err != nil {
		return err
	}
	return c.allowMail()
}

func (c caller) limitMail(ctx context.Context) error {
	if ok, _ := ratelimit.Allow(ctx, ratelimit.UserKey("mail:claim", c.token.UserID), ratelimit.PerMinute(60)); !ok {
		return fault.TooFrequent("领取邮件过于频繁")
	}
	return nil
}

func claimMail(ctx context.Context, c caller, in mailInput) (*mailbox.ClaimResult, error) {
	if err := c.allowMail(); err != nil {
		return nil, err
	}
	if in.ID == 0 || in.ID > math.MaxInt64 {
		return nil, fault.Invalid("邮件编号无效")
	}
	if err := c.limitMail(ctx); err != nil {
		return nil, err
	}
	return mailbox.ClaimGuarded(ctx, c.token.UserID, in.ID, c.guardMail)
}

func claimAllMail(ctx context.Context, c caller, _ struct{}) (*mailbox.ClaimResult, error) {
	if err := c.allowMail(); err != nil {
		return nil, err
	}
	if err := c.limitMail(ctx); err != nil {
		return nil, err
	}
	return mailbox.ClaimAllGuarded(ctx, c.token.UserID, c.guardMail)
}

func mailAudit(in mailInput, out *mailbox.ClaimResult) map[string]string {
	fields := allMailAudit(struct{}{}, out)
	if in.ID != 0 {
		fields["mail_id"] = strconv.FormatUint(in.ID, 10)
	}
	return fields
}

func allMailAudit(_ struct{}, out *mailbox.ClaimResult) map[string]string {
	fields := map[string]string{}
	if out != nil {
		fields["mails_claimed"] = strconv.Itoa(out.Claimed)
		fields["mails_skipped"] = strconv.Itoa(out.Skipped)
		fields["rewards_received"] = assetSummary(out.Received)
	}
	return fields
}
