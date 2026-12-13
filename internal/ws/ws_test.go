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
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"golang.org/x/time/rate"
)

func resetHubState(t *testing.T) {
	t.Helper()
	cleanup := func() {
		clientsMu.Lock()
		clients = map[uint64]map[*Client]struct{}{}
		clientsMu.Unlock()
		for i := range workers {
			workers[i].mu.Lock()
			workers[i].refs = nil
			workers[i].pubsub = nil
			workers[i].mu.Unlock()
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func TestEncodeSinglePass(t *testing.T) {
	type payload struct {
		Count int    `json:"count"`
		Name  string `json:"name"`
	}
	var nilSlice []int

	cases := []struct {
		name string
		msg  Message
		data interface{}
		want string
	}{
		{
			name: "nil data omits field",
			msg:  Message{Type: TypePong, ID: "1"},
			data: nil,
			want: `{"type":"pong","id":"1"}`,
		},
		{
			name: "error without data",
			msg:  Message{Type: TypeError, ID: "2", ErrorMsg: MessageInvalid},
			data: nil,
			want: `{"type":"error","id":"2","error_msg":"消息格式不正确"}`,
		},
		{
			name: "empty slice keeps data field",
			msg:  Message{Type: "test:list", ID: "3"},
			data: []int{},
			want: `{"type":"test:list","id":"3","data":[]}`,
		},
		{
			name: "typed nil slice marshals as null",
			msg:  Message{Type: "test:null"},
			data: nilSlice,
			want: `{"type":"test:null","data":null}`,
		},
		{
			name: "zero int keeps data field",
			msg:  Message{Type: "test:zero"},
			data: 0,
			want: `{"type":"test:zero","data":0}`,
		},
		{
			name: "false bool keeps data field",
			msg:  Message{Type: "test:bool"},
			data: false,
			want: `{"type":"test:bool","data":false}`,
		},
		{
			name: "empty string keeps data field",
			msg:  Message{Type: "test:str"},
			data: "",
			want: `{"type":"test:str","data":""}`,
		},
		{
			name: "struct payload matches single pass",
			msg:  Message{Type: "auction:updated", ID: "9"},
			data: payload{Count: 4, Name: "crate"},
			want: `{"type":"auction:updated","id":"9","data":{"count":4,"name":"crate"}}`,
		},
	}

	for _, tc := range cases {
		got, err := encode(tc.msg, tc.data)
		if err != nil {
			t.Fatalf("%s: encode failed: %v", tc.name, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, string(got), tc.want)
		}
	}
}

func TestShardRoutingAndGrouping(t *testing.T) {
	if got := shardOf(shardCount + 5); got != 5 {
		t.Fatalf("shardOf = %d, want 5", got)
	}
	if got := shardChannel(7); got != "blindcrate:ws:shard:7" {
		t.Fatalf("shardChannel = %q, want blindcrate:ws:shard:7", got)
	}
	if got := workerAnchorChannel(2); got != "blindcrate:ws:worker:2" {
		t.Fatalf("workerAnchorChannel = %q, want blindcrate:ws:worker:2", got)
	}

	ch0 := initialWorkerChannels(0, map[uint64]int{4: 2, 8: 0})
	if !slices.Equal(ch0, []string{broadcastChannel, "blindcrate:ws:shard:4"}) {
		t.Fatalf("worker 0 channels = %v", ch0)
	}
	ch1 := initialWorkerChannels(1, nil)
	if !slices.Equal(ch1, []string{"blindcrate:ws:worker:1"}) {
		t.Fatalf("worker 1 channels = %v", ch1)
	}

	groups := groupUsersByShard([]uint64{10, 10 + shardCount, 10, 3, 3 + shardCount*2})
	if len(groups) != 2 {
		t.Fatalf("expected 2 shard groups, got %d (%v)", len(groups), groups)
	}
	if !slices.Equal(groups[10], []uint64{10, 10 + shardCount}) {
		t.Fatalf("shard 10 group = %v", groups[10])
	}
	if !slices.Equal(groups[3], []uint64{3, 3 + shardCount*2}) {
		t.Fatalf("shard 3 group = %v", groups[3])
	}
}

func TestWireRoundTripAndDispatch(t *testing.T) {
	resetHubState(t)

	ctx := context.Background()
	c1a := newClient(101, "sess-a", nil, func() {})
	c1b := newClient(101, "sess-b", nil, func() {})
	c2 := newClient(202, "sess-c", nil, func() {})

	for _, c := range []*Client{c1a, c1b, c2} {
		if err := addClient(ctx, c); err != nil {
			t.Fatalf("addClient(%d): %v", c.userID, err)
		}
	}

	// 验证分片引用计数与单用户连接数上限
	s1 := shardOf(101)
	if got := workerOf(s1).refs[s1]; got != 2 {
		t.Fatalf("shard %d refs = %d, want 2", s1, got)
	}
	var extras []*Client
	for i := 0; i < maxConnsPerUser-2; i++ {
		c := newClient(101, "extra", nil, func() {})
		if err := addClient(ctx, c); err != nil {
			t.Fatalf("addClient extra %d: %v", i, err)
		}
		extras = append(extras, c)
	}
	if err := addClient(ctx, newClient(101, "overflow", nil, func() {})); !errors.Is(err, errTooManyConnections) {
		t.Fatalf("expected errTooManyConnections, got %v", err)
	}
	for _, c := range extras {
		removeClient(c)
	}
	if got := workerOf(s1).refs[s1]; got != 2 {
		t.Fatalf("shard %d refs after removing extras = %d, want 2", s1, got)
	}

	// 定向发送仅送达本地目标用户, 非本地用户不投递
	frame := []byte(`{"type":"match:found","data":{"id":7}}`)
	dispatch(encodeSendPayload([]uint64{101, 999}, frame))
	for _, c := range []*Client{c1a, c1b} {
		select {
		case got := <-c.sendCh:
			if string(got) != string(frame) {
				t.Fatalf("client %s got %s, want %s", c.sessionID, string(got), string(frame))
			}
		default:
			t.Fatalf("client %s did not receive targeted frame", c.sessionID)
		}
	}
	select {
	case unexpected := <-c2.sendCh:
		t.Fatalf("non-target client 202 received unexpected frame: %s", string(unexpected))
	default:
	}

	// 广播送达全部本地连接
	bcast := []byte(`{"type":"sys:notice","data":"ok"}`)
	dispatch(encodeBroadcastPayload(bcast))
	for _, c := range []*Client{c1a, c1b, c2} {
		select {
		case got := <-c.sendCh:
			if string(got) != string(bcast) {
				t.Fatalf("broadcast client %s got %s, want %s", c.sessionID, string(got), string(bcast))
			}
		default:
			t.Fatalf("broadcast client %s did not receive frame", c.sessionID)
		}
	}

	// 单会话登出仅断开匹配的 sessionID
	dispatch(encodeDisconnectPayload(101, "sess-a", "", SessionExpired))
	select {
	case ce := <-c1a.closeCh:
		if ce.Code != StatusUnauthorized || ce.Reason != SessionExpired {
			t.Fatalf("c1a close = %+v, want 4001/%q", ce, SessionExpired)
		}
	default:
		t.Fatal("c1a was not closed on single-session revoke")
	}
	select {
	case ce := <-c1b.closeCh:
		t.Fatalf("c1b should remain open on sess-a logout, got %+v", ce)
	default:
	}

	// 修改密码保留当前 session, 断开其他 session
	dispatch(encodeDisconnectPayload(101, "", "sess-a", SessionExpired))
	select {
	case ce := <-c1b.closeCh:
		if ce.Code != StatusUnauthorized || ce.Reason != SessionExpired {
			t.Fatalf("c1b close = %+v, want 4001/%q", ce, SessionExpired)
		}
	default:
		t.Fatal("c1b was not closed when keepSessionID=sess-a")
	}
	select {
	case ce := <-c1a.closeCh:
		t.Fatalf("c1a should be kept when keepSessionID=sess-a, got %+v", ce)
	default:
	}

	// 封禁/停用断开该用户的全部连接并携带 ForcedOffline
	dispatch(encodeDisconnectPayload(202, "", "", ForcedOffline))
	select {
	case ce := <-c2.closeCh:
		if ce.Code != StatusUnauthorized || ce.Reason != ForcedOffline {
			t.Fatalf("c2 close = %+v, want 4001/%q", ce, ForcedOffline)
		}
	default:
		t.Fatal("c2 was not closed on DisconnectUser payload")
	}

	// 异常载荷不应 panic 或误发消息
	for _, bad := range []string{"", "X:1", "S:bad\n{}", "S:1", "B", "D:bad|a|b|c", "D:1|only2"} {
		dispatch(bad)
	}

	// 移除全部连接后分片引用应归零并清理
	removeClient(c1a)
	removeClient(c1b)
	removeClient(c2)
	if _, ok := workerOf(s1).refs[s1]; ok {
		t.Fatalf("shard %d ref not cleaned after removing all clients", s1)
	}
}

func TestClientAsyncOrderedInboundAndBackpressure(t *testing.T) {
	const testMsgType = "test:async_order"

	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var order []int

	handlers[testMsgType] = func(ctx context.Context, client *Client, data json.RawMessage) (interface{}, error) {
		var seq int
		if err := json.Unmarshal(data, &seq); err != nil {
			return nil, err
		}
		if seq == 1 {
			close(started)
			<-release
		}
		mu.Lock()
		order = append(order, seq)
		mu.Unlock()
		return seq, nil
	}
	t.Cleanup(func() { delete(handlers, testMsgType) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := newClient(7, "sess-async", nil, cancel)

	// 放宽令牌桶限流以便验证有界队列的异步顺序和背压行为
	client.limiter = rate.NewLimiter(rate.Inf, handleQueueSize+10)

	var wg sync.WaitGroup

	// 发送首条慢消息, handle 必须立即返回而不阻塞 readLoop
	client.handle(ctx, &wg, []byte(`{"type":"test:async_order","id":"m1","data":1}`))
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("async inbound worker did not start handler")
	}

	// 慢业务执行期间, ping 应立即收到 pong 而不被排队阻塞
	client.handle(ctx, &wg, []byte(`{"type":"ping","id":"p1"}`))
	select {
	case raw := <-client.sendCh:
		if string(raw) != `{"type":"pong","id":"p1"}` {
			t.Fatalf("ping reply = %s, want pong", string(raw))
		}
	case <-time.After(time.Second):
		t.Fatal("ping was blocked by slow business handler")
	}

	// 填满剩余的 handleQueueSize 个排队槽位, 验证顺序与背压拒绝
	for i := 2; i <= handleQueueSize+1; i++ {
		raw, _ := json.Marshal(Message{Type: testMsgType, ID: "q", Data: json.RawMessage(strconv.Itoa(i))})
		client.handle(ctx, &wg, raw)
	}
	client.handle(ctx, &wg, []byte(`{"type":"test:async_order","id":"overflow","data":999}`))

	select {
	case raw := <-client.sendCh:
		var msg Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("unmarshal overflow reply: %v", err)
		}
		if msg.ID != "overflow" || msg.ErrorMsg != ratelimit.TooManyRequests {
			t.Fatalf("overflow reply = %+v, want id=overflow err=%q", msg, ratelimit.TooManyRequests)
		}
	case <-time.After(time.Second):
		t.Fatal("expected immediate backpressure reply when handleQueueSize exceeded")
	}

	// 放行首条消息并等待所有排队消息顺序执行完成
	close(release)
	wg.Wait()

	mu.Lock()
	gotOrder := append([]int(nil), order...)
	mu.Unlock()
	if len(gotOrder) != handleQueueSize+1 {
		t.Fatalf("executed %d jobs, want %d", len(gotOrder), handleQueueSize+1)
	}
	for i, seq := range gotOrder {
		if seq != i+1 {
			t.Fatalf("order[%d] = %d, want %d (full=%v)", i, seq, i+1, gotOrder)
		}
	}

	client.inboundMu.Lock()
	stillDispatching := client.dispatching
	remaining := len(client.inbound)
	client.inboundMu.Unlock()
	if stillDispatching || remaining != 0 {
		t.Fatalf("worker did not exit cleanly: dispatching=%v remaining=%d", stillDispatching, remaining)
	}
}
