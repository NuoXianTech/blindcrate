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
	"encoding/json"
	"errors"
	"runtime/debug"
	"sync"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/fault"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/otel_trace"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"github.com/coder/websocket"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/time/rate"
)

// inboundJob 待异步顺序执行的单条入站业务消息
type inboundJob struct {
	msg     Message
	handler HandlerFunc
	size    int
}

// Client 一个 WebSocket 连接, 同一用户可以同时有多个连接(多个页面或设备)
type Client struct {
	userID      uint64
	sessionID   string
	conn        *websocket.Conn
	sendCh      chan []byte               // 待发送的消息, 由 writeLoop 依次写出
	closeCh     chan websocket.CloseError // 其他 goroutine 发起的关闭, 由 writeLoop 完成关闭握手
	cancel      context.CancelFunc        // 取消后连接立即断开
	limiter     *rate.Limiter             // 限制交给处理函数的消息频率
	kickOnce    sync.Once
	inboundMu   sync.Mutex
	inbound     []inboundJob // 按到达顺序排队的入站业务消息, 避免耗时处理阻塞 readLoop 与 Pong
	dispatching bool
}

func newClient(userID uint64, sessionID string, conn *websocket.Conn, cancel context.CancelFunc) *Client {
	return &Client{
		userID:    userID,
		sessionID: sessionID,
		conn:      conn,
		sendCh:    make(chan []byte, sendQueueSize),
		closeCh:   make(chan websocket.CloseError, 1),
		cancel:    cancel,
		limiter:   rate.NewLimiter(messageRate, messageBurst),
	}
}

// UserID 连接所属的用户
func (c *Client) UserID() uint64 {
	return c.userID
}

// serve 处理连接直到断开: 当前 goroutine 持续读消息与控制帧, 写消息和心跳各占一个 goroutine,
// 业务处理函数按需拉起单协程顺序消费, 空闲时不占用额外 goroutine
func (c *Client) serve(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { c.writeLoop(ctx) })
	wg.Go(func() { c.heartbeatLoop(ctx) })

	c.readLoop(ctx, &wg)

	// 读取结束说明连接已断开, 取消上下文并等待写协程、心跳协程与在途业务处理退出
	c.cancel()
	wg.Wait()
}

// send 把消息放入发送队列, 不阻塞调用方; 队列已满说明客户端处理不过来, 直接断开, 由客户端重连后重新拉取数据
func (c *Client) send(frame []byte) {
	select {
	case c.sendCh <- frame:
	default:
		c.kickOnce.Do(func() {
			logger.WarnF(context.Background(), "[WebSocket] send queue of %d is full, disconnect", c.userID)
			c.cancel()
		})
	}
}

// close 以指定的关闭码断开连接, 不阻塞调用方
func (c *Client) close(code websocket.StatusCode, reason string) {
	select {
	case c.closeCh <- websocket.CloseError{Code: code, Reason: reason}:
	default:
		// 已经有一个关闭请求
	}
}

// readLoop 持续读取客户端消息与 Pong 控制帧, 连接断开时返回
func (c *Client) readLoop(ctx context.Context, wg *sync.WaitGroup) {
	for {
		typ, data, err := c.conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			_ = c.conn.Close(websocket.StatusUnsupportedData, BinaryUnsupported)
			return
		}
		c.handle(ctx, wg, data)
	}
}

// writeLoop 依次写出发送队列中的消息, 收到关闭请求时完成关闭握手后退出
func (c *Client) writeLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ce := <-c.closeCh:
			_ = c.conn.Close(ce.Code, ce.Reason)
			return
		case frame := <-c.sendCh:
			if err := c.write(ctx, frame); err != nil {
				_ = c.conn.CloseNow()
				return
			}
		}
	}
}

// write 写出一条消息, 超时后连接会被直接关闭
func (c *Client) write(ctx context.Context, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, frame)
}

// heartbeatLoop 定期 ping 客户端, 并低频兜底校验 session 有效性(主动吊销由事件驱动立即断开)
func (c *Client) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	lastSessionCheck := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		// 客户端没有及时回复 pong, 视为连接已断开
		if err := c.ping(ctx); err != nil {
			_ = c.conn.CloseNow()
			return
		}

		// 登出、改密码、封禁和停用会经事件驱动立即断开, 此处仅低频兜底 TTL 自然过期或漏通知
		if time.Since(lastSessionCheck) < sessionCheckInterval {
			continue
		}
		active, err := auth.IsSessionActive(ctx, c.userID, c.sessionID)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Redis 暂时不可用时保留连接, 下次心跳再检查
			logger.ErrorF(ctx, "[WebSocket] check session of %d failed: %v", c.userID, err)
			continue
		}
		lastSessionCheck = time.Now()
		if !active {
			_ = c.conn.Close(StatusUnauthorized, SessionExpired)
			return
		}
	}
}

// ping 发送 ping 并等待客户端回复 pong
func (c *Client) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pongTimeout)
	defer cancel()
	return c.conn.Ping(ctx)
}

// handle 校验并分发一条客户端消息: ping 与错误消息立即回复, 业务消息投入有界顺序队列异步执行
func (c *Client) handle(ctx context.Context, wg *sync.WaitGroup, raw []byte) {
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil || msg.Type == "" {
		c.reply(ctx, Message{Type: TypeError, ID: msg.ID, ErrorMsg: MessageInvalid}, nil)
		return
	}
	if msg.Type == TypePing {
		c.reply(ctx, Message{Type: TypePong, ID: msg.ID}, nil)
		return
	}
	handler, ok := handlers[msg.Type]
	if !ok {
		c.reply(ctx, Message{Type: msg.Type, ID: msg.ID, ErrorMsg: MessageTypeUnknown}, nil)
		return
	}

	// 处理函数可能读写数据库, 限制单个连接的处理频率; ping 和无法处理的消息不计入
	if !c.limiter.Allow() {
		c.reply(ctx, Message{Type: msg.Type, ID: msg.ID, ErrorMsg: ratelimit.TooManyRequests}, nil)
		return
	}
	c.enqueue(ctx, wg, inboundJob{msg: msg, handler: handler, size: len(raw)})
}

// enqueue 将业务消息放入有界顺序队列, 按需拉起单协程顺序消费; 队列满时按限流拒绝
func (c *Client) enqueue(ctx context.Context, wg *sync.WaitGroup, job inboundJob) {
	c.inboundMu.Lock()
	if len(c.inbound) >= handleQueueSize {
		c.inboundMu.Unlock()
		c.reply(ctx, Message{Type: job.msg.Type, ID: job.msg.ID, ErrorMsg: ratelimit.TooManyRequests}, nil)
		return
	}
	c.inbound = append(c.inbound, job)
	startWorker := !c.dispatching
	if startWorker {
		c.dispatching = true
	}
	c.inboundMu.Unlock()

	if startWorker {
		wg.Go(func() { c.drainInbound(ctx) })
	}
}

// drainInbound 按 FIFO 顺序逐条执行待处理的入站业务消息, 排空或连接断开后退出释放协程
func (c *Client) drainInbound(ctx context.Context) {
	for {
		c.inboundMu.Lock()
		if ctx.Err() != nil || len(c.inbound) == 0 {
			clear(c.inbound)
			c.inbound = nil
			c.dispatching = false
			c.inboundMu.Unlock()
			return
		}
		job := c.inbound[0]
		copy(c.inbound, c.inbound[1:])
		c.inbound[len(c.inbound)-1] = inboundJob{}
		c.inbound = c.inbound[:len(c.inbound)-1]
		c.inboundMu.Unlock()

		c.execute(ctx, job)
	}
}

// execute 执行单条业务处理函数、记录链路追踪与日志并回写响应
func (c *Client) execute(ctx context.Context, job inboundJob) {
	// 每条消息单独记录 trace, 与 HTTP 请求一样按采样率采样
	ctx, span := otel_trace.Start(ctx, "WebSocket_"+job.msg.Type, trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("ws.type", job.msg.Type),
		attribute.Int("ws.message_size", job.size),
	)

	start := time.Now()
	result, err := c.call(ctx, job.handler, job.msg.Data)
	latency := time.Since(start)

	reply := Message{Type: job.msg.Type, ID: job.msg.ID}
	if err != nil {
		reply.ErrorMsg = err.Error()
		result = nil
		span.SetStatus(codes.Error, reply.ErrorMsg)
	}
	c.reply(ctx, reply, result)

	logger.InfoF(
		ctx,
		"[WebSocket] %s %d\nStartTime: %s\nLatency: %d\nErrorMsg: %s",
		job.msg.Type,
		c.userID,
		start.Format(time.RFC3339),
		latency.Milliseconds(),
		reply.ErrorMsg,
	)
}

// call 调用处理函数, panic 时按内部错误回复, 不影响连接上的后续消息
func (c *Client) call(ctx context.Context, handler HandlerFunc, data json.RawMessage) (result interface{}, err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.ErrorF(ctx, "[WebSocket] handler panic: %v\n%s", r, debug.Stack())
			result, err = nil, errors.New(fault.InternalError)
		}
	}()
	return handler(ctx, c, data)
}

// reply 把回复放入发送队列
func (c *Client) reply(ctx context.Context, msg Message, data interface{}) {
	frame, err := encode(msg, data)
	if err != nil {
		logger.ErrorF(ctx, "[WebSocket] encode reply of %s failed: %v", msg.Type, err)
		frame, _ = encode(Message{Type: msg.Type, ID: msg.ID, ErrorMsg: fault.InternalError}, nil)
	}
	c.send(frame)
}
