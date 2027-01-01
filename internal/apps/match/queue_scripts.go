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

package match

import (
	"github.com/redis/go-redis/v9"
)

// queueKeys 返回操作某个玩法队列时传给 Lua 脚本的固定键组:
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃队列玩法集合。
func queueKeys(modeCode string) []string {
	return []string{queueKeyPrefix + modeCode, queueUsersKey, queueOriginsKey, queueModesKey}
}

// joinScript 用户不在任何队列中时加入队列, 同时记录匹配版本、来源与活跃玩法集合
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 用户 ID, ARGV[2] 玩法, ARGV[3] 当前毫秒时间戳, ARGV[4] 来源。智能体额外传入 KEYS[5] 截止时间集合和 ARGV[5] 截止毫秒。
// 返回 {0, 加入时间}: 新加入; {1, 加入时间}: 已在同一个队列中; {2, 玩法}: 已在其他队列中。
var joinScript = redis.NewScript(`
local current = redis.call('HGET', KEYS[2], ARGV[1])
if not current then
	local pending = redis.call('HGET', KEYS[3], ARGV[1])
	if pending and cjson.decode(pending).agent and redis.call('ZSCORE','blindcrate:matchmaking:agent_deadlines',ARGV[1]) then
		return {2, ARGV[2]}
	end
end
if current then
	local previous = cjson.decode(redis.call('HGET', KEYS[3], ARGV[1]) or '{}').agent
	local nextTicket = cjson.decode(ARGV[4]).agent
	if (previous or nextTicket) and (not previous or not nextTicket or previous.token_id ~= nextTicket.token_id or previous.request_id ~= nextTicket.request_id or previous.practice_policy ~= nextTicket.practice_policy) then
		return {2, current}
	end
	if current ~= ARGV[2] then
		return {2, current}
	end
	redis.call('SADD', KEYS[4], ARGV[2])
	return {1, redis.call('ZSCORE', KEYS[1], ARGV[1])}
end
if ARGV[5] then
	local t = cjson.decode(ARGV[4]).agent
	if redis.call('EXISTS', 'blindcrate:agent:result:'..t.token_id..':'..t.request_id) == 1 then
		return {3, ARGV[2]}
	end
	redis.call('ZADD', KEYS[5], ARGV[5], ARGV[1])
end
redis.call('HSET', KEYS[2], ARGV[1], ARGV[2])
redis.call('ZADD', KEYS[1], ARGV[3], ARGV[1])
redis.call('SADD', KEYS[4], ARGV[2])
if ARGV[4] == '' then
	redis.call('HDEL', KEYS[3], ARGV[1])
else
	redis.call('HSET', KEYS[3], ARGV[1], ARGV[4])
end
return {0, ARGV[3]}
`)

// leaveScript 用户仍在这个队列中时移出, 队列清空时同步移出活跃玩法集合
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 用户 ID, ARGV[2] 玩法, ARGV[3] 可选的匹配版本。
var leaveScript = redis.NewScript(`
if redis.call('HGET', KEYS[2], ARGV[1]) == ARGV[2] then
	local snapshot=redis.call('HGET', KEYS[3], ARGV[1])
	if ARGV[4] and snapshot ~= ARGV[4] then return 0 end
	if ARGV[3] then
		local origin = snapshot and cjson.decode(snapshot) or {}
		if (origin.match_id or '0') ~= ARGV[3] then
			return 0
		end
	end
	local t=snapshot and cjson.decode(snapshot).agent
	if t then
		redis.call('SET','blindcrate:agent:result:'..t.token_id..':'..t.request_id,'cancelled','EX',900)
		redis.call('PUBLISH','blindcrate:agent:events:'..t.token_id,'changed')
	end
	redis.call('HDEL', KEYS[2], ARGV[1])
	redis.call('HDEL', KEYS[3], ARGV[1])
	redis.call('ZREM', KEYS[1], ARGV[1])
	if redis.call('ZCARD', KEYS[1]) == 0 then
		redis.call('SREM', KEYS[4], ARGV[2])
	end
	return 1
end
return 0
`)

// popScript 按加入顺序挑出可以同局的人: 凑满 ARGV[1] 人时取出; 凑不满时, 最早加入的人等到补位时间后至少有 ARGV[2] 人也取出, 由人机补齐
//
// 同一 IP 或同一设备的人不同局; 最近一起打过的人优先不同局, 最早加入的人等到补位时间(不补位的玩法为立即)后放宽:
// 放宽后能凑满时取凑满的一批, 否则取不放宽、放宽时挑出的人中人多的一批。没有来源的人不受限制, 来源见 queueOrigin。
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 每局最多的真人数, ARGV[2] 开局至少需要的真人数, ARGV[3] 加入时间不晚于它的人可以补位(为空表示不补位),
// ARGV[4] 玩法, ARGV[5] 候选扫描窗口上限(默认 128, 单人玩法固定只扫队首 1 人)。
// 返回 {用户 ID, 加入时间, 入队时的上一局 ID, 来源快照, ...}。回队使用取出时的来源, 不依赖处理期间可能被清理的全局哈希。
const popScriptSource = `
local count = tonumber(ARGV[1])
local least = tonumber(ARGV[2])
local scanLimit = tonumber(ARGV[5]) or 128
if count <= 1 then
	scanLimit = 1
elseif scanLimit < count then
	scanLimit = count
end
local members = redis.call('ZRANGE', KEYS[1], 0, scanLimit - 1, 'WITHSCORES')
if #members == 0 then
	redis.call('SREM', KEYS[4], ARGV[4])
	return {}
end

local origins = {}
local rawOrigins = {}
local function origin(member)
	local o = origins[member]
	if o == nil then
		local raw = redis.call('HGET', KEYS[3], member)
		if raw and raw ~= '' then
			rawOrigins[member] = raw
			local decoded = cjson.decode(raw)
			if type(decoded) == 'table' then
				o = decoded
			else
				o = {}
			end
			if type(o.recent) == 'table' and #o.recent > 0 then
				local set = {}
				for _, r in ipairs(o.recent) do
					set[r] = true
				end
				o._recent = set
			end
		else
			rawOrigins[member] = '{}'
			o = {}
		end
		origins[member] = o
	end
	return o
end

-- 按加入顺序挑人, 用哈希集合做 O(1) 冲突判定; 最早加入的人总会被挑中
local function pick(strict)
	local picked = {}
	local pickedIDs = {}
	local usedIP = {}
	local usedDevice = {}
	local blockedRecent = nil
	if strict then
		blockedRecent = {}
	end
	for i = 1, #members, 2 do
		local m = members[i]
		local o = origin(m)
		local conflict = false
		if type(o.ip) == 'string' and o.ip ~= '' and usedIP[o.ip] then
			conflict = true
		elseif type(o.device) == 'string' and o.device ~= '' and usedDevice[o.device] then
			conflict = true
		elseif strict then
			if blockedRecent[m] then
				conflict = true
			elseif o._recent then
				for k = 1, #pickedIDs do
					if o._recent[pickedIDs[k]] then
						conflict = true
						break
					end
				end
			end
		end
		if not conflict then
			picked[#picked + 1] = i
			if #picked == count then
				break
			end
			pickedIDs[#pickedIDs + 1] = m
			if type(o.ip) == 'string' and o.ip ~= '' then
				usedIP[o.ip] = true
			end
			if type(o.device) == 'string' and o.device ~= '' then
				usedDevice[o.device] = true
			end
			if strict and type(o.recent) == 'table' then
				for _, r in ipairs(o.recent) do
					blockedRecent[r] = true
				end
			end
		end
	end
	return picked
end

local function take(picked)
	local popped = {}
	local zremArgs = {}
	for _, i in ipairs(picked) do
		local m = members[i]
		zremArgs[#zremArgs + 1] = m
		local o = origin(m)
		popped[#popped + 1] = m
		popped[#popped + 1] = members[i + 1]
		popped[#popped + 1] = o.match_id or '0'
		popped[#popped + 1] = rawOrigins[m]
	end
	if #zremArgs > 0 then
		redis.call('ZREM', KEYS[1], unpack(zremArgs))
		local modes = redis.call('HMGET', KEYS[2], unpack(zremArgs))
		local hdelArgs = {}
		for idx = 1, #zremArgs do
			if modes[idx] == ARGV[4] then
				hdelArgs[#hdelArgs + 1] = zremArgs[idx]
			end
		end
		if #hdelArgs > 0 then
			redis.call('HDEL', KEYS[2], unpack(hdelArgs))
		end
	end
	if redis.call('ZCARD', KEYS[1]) == 0 then
		redis.call('SREM', KEYS[4], ARGV[4])
	end
	return popped
end

local strict = pick(true)
if #strict == count then
	return take(strict)
end
if ARGV[3] ~= '' and tonumber(members[2]) > tonumber(ARGV[3]) then
	return {}
end
local relaxed = pick(false)
if #relaxed == count then
	return take(relaxed)
end
if ARGV[3] == '' then
	return {}
end
-- 取人多的一批, 一样多时取不放宽的; 只取不放宽的一批会把和别人最近打过的人留在队列里, 剩下的人可能凑不够开局
local best = strict
if #relaxed > #strict then
	best = relaxed
end
if #best >= least then
	return take(best)
end
return {}
`

var popScript = redis.NewScript(popScriptSource)

// forgetScript 删除已不在任何队列中的用户的来源, 处理完取出的一批人后调用; 放回队列和已重新加入的人保留
//
// KEYS[1] 用户所在的队列, KEYS[2] 来源; ARGV 为用户 ID。
var forgetScript = redis.NewScript(`
for _, member in ipairs(ARGV) do
	if redis.call('HEXISTS', KEYS[1], member) == 0 then
		redis.call('HDEL', KEYS[2], member)
	end
end
return 0
`)

// requeueScript 把取出后没能开局的用户按原来的加入时间放回队列, 已在其他队列中的用户跳过
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合;
// ARGV[1] 玩法, 之后为 {用户 ID, 加入时间, 来源快照, ...}。
var requeueScript = redis.NewScript(`
local added = false
for i = 2, #ARGV, 3 do
	if redis.call('HSETNX', KEYS[2], ARGV[i], ARGV[1]) == 1 then
		redis.call('ZADD', KEYS[1], ARGV[i + 1], ARGV[i])
		redis.call('HSET', KEYS[3], ARGV[i], ARGV[i + 2])
		added = true
	end
end
if added then
	redis.call('SADD', KEYS[4], ARGV[1])
end
return 0
`)

// dropScript 取出队列中的所有用户并移出活跃玩法集合, 用于玩法已不存在的队列
//
// KEYS[1] 队列, KEYS[2] 用户所在的队列, KEYS[3] 来源, KEYS[4] 活跃玩法集合; ARGV[1] 玩法。返回取出的用户 ID。
var dropScript = redis.NewScript(`
local popped = redis.call('ZRANGE', KEYS[1], 0, -1)
for _, member in ipairs(popped) do
	redis.call('ZREM', KEYS[1], member)
	if redis.call('HGET', KEYS[2], member) == ARGV[1] then
		local raw = redis.call('HGET', KEYS[3], member)
		local t = raw and cjson.decode(raw).agent
		if t then
			redis.call('SET','blindcrate:agent:result:'..t.token_id..':'..t.request_id,'rejected:匹配玩法已关闭','EX',900,'NX')
			redis.call('PUBLISH','blindcrate:agent:events:'..t.token_id,'changed')
		end
		redis.call('HDEL', KEYS[2], member)
		redis.call('HDEL', KEYS[3], member)
	end
end
redis.call('SREM', KEYS[4], ARGV[1])
return popped
`)
