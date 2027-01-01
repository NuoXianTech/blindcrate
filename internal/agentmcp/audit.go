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
	"strconv"
	"strings"

	"github.com/NuoXianTech/blindcrate/internal/apps/reward"
)

// 仅记录白名单字段。不复制请求体、余额、出价情报、错误原文或完整对局快照。
func addIdentifier(fields map[string]string, key, value string) {
	if requestPattern.MatchString(value) && !strings.HasPrefix(value, "bc_") {
		fields[key] = value
	}
}

// 使用结算结果中的货币代码、物品 ID 和最小单位数量，不记录名称、链接或账户余额。
func assetSummary(lines []reward.Line) string {
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		switch {
		case line.ItemID != 0:
			parts = append(parts, "#"+strconv.FormatUint(line.ItemID, 10)+" × "+strconv.FormatInt(line.Amount, 10))
		case line.Currency != "" && len(line.Currency) <= 32 && requestPattern.MatchString(line.Currency):
			parts = append(parts, line.Currency+" "+strconv.FormatInt(line.Amount, 10))
		}
	}
	return strings.Join(parts, "、")
}

func (t ticket) auditFields() map[string]string {
	fields := map[string]string{}
	addIdentifier(fields, "request_id", t.RequestID)
	return fields
}

func (in startInput) auditFields() map[string]string {
	fields := in.ticket.auditFields()
	addIdentifier(fields, "venue", in.Venue)
	addIdentifier(fields, "mode", in.Mode)
	addIdentifier(fields, "practice_policy", in.PracticePolicy)
	return fields
}

func (in bidInput) auditFields() map[string]string {
	fields := in.ticket.auditFields()
	fields["round"] = strconv.Itoa(int(in.Round))
	fields["amount"] = strconv.FormatInt(in.Amount, 10)
	return fields
}

func (in itemInput) auditFields() map[string]string {
	fields := in.ticket.auditFields()
	fields["round"] = strconv.Itoa(int(in.Round))
	fields["item_id"] = strconv.FormatUint(in.ItemID, 10)
	return fields
}

func gameAudit[I interface{ auditFields() map[string]string }](in I, out game) map[string]string {
	fields := in.auditFields()
	addIdentifier(fields, "match_id", out.MatchID)
	if out.Status != "" {
		fields["match_status"] = out.Status
	}
	return fields
}

func ticketAudit(in ticket, _ itemList) map[string]string { return in.auditFields() }

func reviewAudit(in reviewInput, _ review) map[string]string {
	fields := map[string]string{}
	addIdentifier(fields, "match_id", in.MatchID)
	return fields
}

func venueAudit(in venueInput, _ venueDetail) map[string]string {
	fields := map[string]string{}
	addIdentifier(fields, "venue", in.Venue)
	return fields
}
