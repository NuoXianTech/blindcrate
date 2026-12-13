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

package ws

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	goredis "github.com/redis/go-redis/v9"
)

// errTooManyConnections 同一用户在当前实例上的连接数已达上限
var errTooManyConnections = errors.New("ws: too many connections")

// shardWorker 负责一部分分片频道的动态订阅与并行消费
type shardWorker struct {
	mu     sync.Mutex
	pubsub *goredis.PubSub
	refs   map[uint64]int
}

var (
	// clients 当前 API 实例上的连接, 按用户分组
	clients   = map[uint64]map[*Client]struct{}{}
	clientsMu sync.RWMutex

	// workers 并行消费分片与广播频道的订阅工作组
	workers   [shardWorkerCount]shardWorker
	startOnce sync.Once
)

func init() {
	// 登出、改密码、封禁、停用和管理员改密时立即推送断开对应会话的长连接, 无需等心跳兜底
	auth.OnSessionRevoke(func(ctx context.Context, userID uint64, sessionID, keepSessionID string) {
		if db.Redis == nil {
			return
		}
		if err := disconnectSessions(ctx, userID, sessionID, keepSessionID); err != nil {
			logger.ErrorF(ctx, "[WebSocket] publish session revoke of %d failed: %v", userID, err)
		}
	})
}

// Start 初始化分片订阅工作组并开始消费 Redis Pub/Sub 事件, API 服务启动时调用一次
func Start() error {
	var err error
	startOnce.Do(func() {
		ctx := context.Background()
		for i := range workers {
			w := &workers[i]
			w.mu.Lock()
			channels := initialWorkerChannels(i, w.refs)
			ps := db.Redis.Subscribe(ctx, channels...)

			// 等待首个订阅确认, 确保连接进入 Pub/Sub 模式并就绪
			if _, err = ps.Receive(ctx); err != nil {
				_ = ps.Close()
				w.mu.Unlock()
				closeWorkers(i)
				return
			}
			w.pubsub = ps
			w.mu.Unlock()
		}
		for i := range workers {
			ps := workers[i].pubsub
			go func() {
				for msg := range ps.Channel(goredis.WithChannelSize(pubsubChannelSize)) {
					dispatch(msg.Payload)
				}
			}()
		}
	})
	return err
}

// initialWorkerChannels 构造工作协程启动时的初始订阅列表: 0 号订广播, 其余订常驻锚点, 并带上已有活跃分片
func initialWorkerChannels(workerIdx int, refs map[uint64]int) []string {
	channels := make([]string, 0, 1+len(refs))
	if workerIdx == 0 {
		channels = append(channels, broadcastChannel)
	} else {
		channels = append(channels, workerAnchorChannel(workerIdx))
	}
	for shard, count := range refs {
		if count > 0 {
			channels = append(channels, shardChannel(shard))
		}
	}
	return channels
}

// closeWorkers 在 Start 中途失败时回收已建立的前置订阅连接
func closeWorkers(count int) {
	for i := 0; i < count; i++ {
		w := &workers[i]
		w.mu.Lock()
		if w.pubsub != nil {
			_ = w.pubsub.Close()
			w.pubsub = nil
		}
		w.mu.Unlock()
	}
}

// shardOf 计算用户 ID 所属的 Pub/Sub 分片编号
func shardOf(userID uint64) uint64 {
	return userID % shardCount
}

// shardChannel 返回指定分片对应的 Redis 频道名
func shardChannel(shard uint64) string {
	return shardChannelPrefix + strconv.FormatUint(shard, 10)
}

// workerAnchorChannel 返回非 0 号订阅工作协程的常驻锚点频道名
func workerAnchorChannel(workerIdx int) string {
	return workerAnchorPrefix + strconv.Itoa(workerIdx)
}

// workerOf 返回负责指定分片的订阅工作协程
func workerOf(shard uint64) *shardWorker {
	return &workers[shard%shardWorkerCount]
}

// SendToUser 向用户的所有连接推送一条消息, 用户不在线时直接丢弃
func SendToUser(ctx context.Context, userID uint64, msgType string, data interface{}) error {
	return SendToUsers(ctx, []uint64{userID}, msgType, data)
}

// SendToUsers 向多个用户的所有连接推送同一条消息, 按分片批量发布到 Redis
func SendToUsers(ctx context.Context, userIDs []uint64, msgType string, data interface{}) error {
	if len(userIDs) == 0 {
		return nil
	}
	frame, err := encode(Message{Type: msgType}, data)
	if err != nil {
		return err
	}

	// 单用户热路径省去排序和分片 map 分配
	if len(userIDs) == 1 {
		uid := userIDs[0]
		return db.Redis.Publish(ctx, shardChannel(shardOf(uid)), encodeSendPayload(userIDs, frame)).Err()
	}
	groups := groupUsersByShard(userIDs)
	if len(groups) == 1 {
		for shard, ids := range groups {
			return db.Redis.Publish(ctx, shardChannel(shard), encodeSendPayload(ids, frame)).Err()
		}
	}
	pipe := db.Redis.Pipeline()
	for shard, ids := range groups {
		pipe.Publish(ctx, shardChannel(shard), encodeSendPayload(ids, frame))
	}
	_, err = pipe.Exec(ctx)
	return err
}

// Broadcast 向所有在线用户推送一条消息
func Broadcast(ctx context.Context, msgType string, data interface{}) error {
	frame, err := encode(Message{Type: msgType}, data)
	if err != nil {
		return err
	}
	return db.Redis.Publish(ctx, broadcastChannel, encodeBroadcastPayload(frame)).Err()
}

// DisconnectUser 断开用户的所有连接, 用于封禁、停用等需要立即下线的场景, 客户端收到 4001 后不会重连
func DisconnectUser(ctx context.Context, userID uint64) error {
	return publishDisconnect(ctx, userID, "", "", ForcedOffline)
}

// disconnectSessions 断开用户的失效会话连接; 语义与 auth.SessionRevokeHook 一致
func disconnectSessions(ctx context.Context, userID uint64, sessionID, keepSessionID string) error {
	return publishDisconnect(ctx, userID, sessionID, keepSessionID, SessionExpired)
}

// publishDisconnect 把断开连接事件发布到用户所属分片频道
func publishDisconnect(ctx context.Context, userID uint64, sessionID, keepSessionID, reason string) error {
	payload := encodeDisconnectPayload(userID, sessionID, keepSessionID, reason)
	return db.Redis.Publish(ctx, shardChannel(shardOf(userID)), payload).Err()
}

// groupUsersByShard 去重并按分片归组用户 ID, 避免同一用户收到重复消息
func groupUsersByShard(userIDs []uint64) map[uint64][]uint64 {
	sorted := slices.Compact(slices.Sorted(slices.Values(userIDs)))
	groups := make(map[uint64][]uint64, min(len(sorted), shardCount))
	for _, uid := range sorted {
		shard := shardOf(uid)
		groups[shard] = append(groups[shard], uid)
	}
	return groups
}

// encodeSendPayload 构造定向推送的轻量载荷: S:<uid1>,<uid2>\n<frame>
func encodeSendPayload(userIDs []uint64, frame []byte) string {
	var buf [20]byte
	var b strings.Builder
	b.Grow(2 + len(userIDs)*12 + 1 + len(frame))
	b.WriteByte(wireSend)
	b.WriteByte(':')
	for i, uid := range userIDs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(strconv.AppendUint(buf[:0], uid, 10))
	}
	b.WriteByte('\n')
	b.Write(frame)
	return b.String()
}

// encodeBroadcastPayload 构造广播的轻量载荷: B\n<frame>
func encodeBroadcastPayload(frame []byte) string {
	var b strings.Builder
	b.Grow(2 + len(frame))
	b.WriteByte(wireBroadcast)
	b.WriteByte('\n')
	b.Write(frame)
	return b.String()
}

// encodeDisconnectPayload 构造断开连接的轻量载荷: D:<uid>|<sessionID>|<keepSessionID>|<reason>
func encodeDisconnectPayload(userID uint64, sessionID, keepSessionID, reason string) string {
	var buf [20]byte
	var b strings.Builder
	b.Grow(2 + 20 + 3 + len(sessionID) + len(keepSessionID) + len(reason))
	b.WriteByte(wireDisconnect)
	b.WriteByte(':')
	b.Write(strconv.AppendUint(buf[:0], userID, 10))
	b.WriteByte('|')
	b.WriteString(sessionID)
	b.WriteByte('|')
	b.WriteString(keepSessionID)
	b.WriteByte('|')
	b.WriteString(reason)
	return b.String()
}

// parseUserIDs 解析逗号分隔的用户 ID 列表
func parseUserIDs(raw string) ([]uint64, bool) {
	if raw == "" {
		return nil, false
	}
	ids := make([]uint64, 0, strings.Count(raw, ",")+1)
	rest := raw
	for {
		part, next, hasMore := strings.Cut(rest, ",")
		uid, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, false
		}
		ids = append(ids, uid)
		if !hasMore {
			return ids, true
		}
		rest = next
	}
}

// matchesSession 判断连接所属的 session 是否命中本次断开范围
func matchesSession(clientSession, sessionID, keepSessionID string) bool {
	if sessionID != "" {
		return clientSession == sessionID
	}
	if keepSessionID != "" {
		return clientSession != keepSessionID
	}
	return true
}

// dispatch 解析轻量载荷并路由给当前实例上对应的连接, 无本地接收方时不复制消息帧
func dispatch(payload string) {
	if len(payload) == 0 {
		logger.ErrorF(context.Background(), "[WebSocket] empty pubsub payload")
		return
	}
	switch payload[0] {
	case wireSend:
		header, frame, ok := strings.Cut(payload, "\n")
		if !ok || len(header) < 3 || header[1] != ':' {
			logger.ErrorF(context.Background(), "[WebSocket] malformed send payload")
			return
		}
		userIDs, ok := parseUserIDs(header[2:])
		if !ok {
			logger.ErrorF(context.Background(), "[WebSocket] malformed send user_ids: %s", header[2:])
			return
		}
		targets := findClients(userIDs)
		if len(targets) == 0 {
			return
		}
		raw := []byte(frame)
		for _, client := range targets {
			client.send(raw)
		}
	case wireBroadcast:
		if len(payload) < 2 || payload[1] != '\n' {
			logger.ErrorF(context.Background(), "[WebSocket] malformed broadcast payload")
			return
		}
		targets := allClients()
		if len(targets) == 0 {
			return
		}
		raw := []byte(payload[2:])
		for _, client := range targets {
			client.send(raw)
		}
	case wireDisconnect:
		if len(payload) < 3 || payload[1] != ':' {
			logger.ErrorF(context.Background(), "[WebSocket] malformed disconnect payload")
			return
		}
		parts := strings.SplitN(payload[2:], "|", 4)
		if len(parts) != 4 {
			logger.ErrorF(context.Background(), "[WebSocket] malformed disconnect fields")
			return
		}
		userID, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			logger.ErrorF(context.Background(), "[WebSocket] malformed disconnect user_id: %s", parts[0])
			return
		}
		sessionID, keepSessionID, reason := parts[1], parts[2], parts[3]
		if reason == "" {
			reason = ForcedOffline
		}
		for _, client := range findClients([]uint64{userID}) {
			if matchesSession(client.sessionID, sessionID, keepSessionID) {
				client.close(StatusUnauthorized, reason)
			}
		}
	default:
		logger.WarnF(context.Background(), "[WebSocket] unknown pubsub wire prefix: %q", payload[0])
	}
}

// addClient 登记连接并在分片首次出现本地连接时按需订阅对应 Redis 分片频道
func addClient(ctx context.Context, client *Client) error {
	clientsMu.Lock()
	userClients := clients[client.userID]
	if len(userClients) >= maxConnsPerUser {
		clientsMu.Unlock()
		return errTooManyConnections
	}
	if userClients == nil {
		userClients = map[*Client]struct{}{}
		clients[client.userID] = userClients
	}
	userClients[client] = struct{}{}
	clientsMu.Unlock()

	if err := retainShard(ctx, shardOf(client.userID)); err != nil {
		deleteLocalClient(client)
		return err
	}
	return nil
}

// removeClient 移除已断开的连接, 若该分片在当前实例已无活跃连接则退订对应频道
func removeClient(client *Client) {
	if !deleteLocalClient(client) {
		return
	}
	releaseShard(shardOf(client.userID))
}

// deleteLocalClient 从本地连接表移除指定连接, 返回是否原本存在
func deleteLocalClient(client *Client) bool {
	clientsMu.Lock()
	defer clientsMu.Unlock()
	userClients := clients[client.userID]
	if _, ok := userClients[client]; !ok {
		return false
	}
	delete(userClients, client)
	if len(userClients) == 0 {
		delete(clients, client.userID)
	}
	return true
}

// retainShard 递增分片引用计数, 0 -> 1 时在工作协程锁保护下有序订阅该分片频道
func retainShard(ctx context.Context, shard uint64) error {
	w := workerOf(shard)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.refs == nil {
		w.refs = map[uint64]int{}
	}
	if w.refs[shard] == 0 && w.pubsub != nil {
		subCtx, cancel := context.WithTimeout(ctx, pubsubOpTimeout)
		defer cancel()
		if err := w.pubsub.Subscribe(subCtx, shardChannel(shard)); err != nil {
			return err
		}
	}
	w.refs[shard]++
	return nil
}

// releaseShard 递减分片引用计数, 1 -> 0 时在工作协程锁保护下有序退订该分片频道
func releaseShard(shard uint64) {
	w := workerOf(shard)
	w.mu.Lock()
	defer w.mu.Unlock()
	count := w.refs[shard]
	if count <= 0 {
		return
	}
	if count > 1 {
		w.refs[shard] = count - 1
		return
	}
	delete(w.refs, shard)
	if w.pubsub != nil {
		unsubCtx, cancel := context.WithTimeout(context.Background(), pubsubOpTimeout)
		defer cancel()
		if err := w.pubsub.Unsubscribe(unsubCtx, shardChannel(shard)); err != nil {
			logger.WarnF(context.Background(), "[WebSocket] unsubscribe shard %d failed: %v", shard, err)
		}
	}
}

// findClients 查找这些用户在当前实例上的连接
func findClients(userIDs []uint64) []*Client {
	clientsMu.RLock()
	defer clientsMu.RUnlock()
	var result []*Client
	for _, userID := range userIDs {
		for client := range clients[userID] {
			result = append(result, client)
		}
	}
	return result
}

// allClients 当前实例上的所有连接
func allClients() []*Client {
	clientsMu.RLock()
	defer clientsMu.RUnlock()
	var result []*Client
	for _, userClients := range clients {
		for client := range userClients {
			result = append(result, client)
		}
	}
	return result
}
