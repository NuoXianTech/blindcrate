import {test} from 'node:test';
import assert from 'node:assert/strict';
import {scanProgressAt} from './scan.ts';
import {auctionFeedback, scheduleCue} from './audio.ts';

function frame(seconds = 6) {
  return {
    seconds, done: 0, scanning: false, skipped: false, finished: false, locked: false, viewing: false,
    view: {
      match_id: 'match', lot: 1, round: 1, lot_round: 1, phase: 'bidding', venue: {rounds: 2, round_seconds: 20},
      self: {can_bid: true, submitted: false, uses: []},
      lots: [{footprints: [], outcome: ''}, {footprints: [], outcome: ''}],
    },
  };
}

test('首次加载、重复推送、跨局和已经结束的对局不补播', () => {
  const first = frame(3);
  assert.deepEqual(auctionFeedback(undefined, first).cues, []);
  assert.deepEqual(auctionFeedback(first, frame(3)).cues, []);
  const next = frame(2);
  next.view.match_id = 'other';
  assert.deepEqual(auctionFeedback(first, next).cues, []);
  assert.deepEqual(auctionFeedback(first, {...frame(2), finished: true}).cues, []);
});

test('只提醒有操作权且未出价的玩家，跳秒不补播', () => {
  assert.deepEqual(auctionFeedback(frame(), frame(5)).cues, ['tick']);
  assert.deepEqual(auctionFeedback(frame(), frame(2)).cues, ['urgent']);
  for (const now of [frame(0), {...frame(2), locked: true}, frame(3), frame(4)]) {
    if (now.seconds === 3) now.view.self.submitted = true;
    if (now.seconds === 4) now.view.self.can_bid = false;
    assert.deepEqual(auctionFeedback(frame(), now), {cues: [], musicScale: 1});
  }
});

test('换拍品和加轮只提示一次，公开新轮廓时提示扫描', () => {
  const next = frame();
  next.view.lot = 2;
  assert.deepEqual(auctionFeedback(frame(), next).cues, ['lot']);
  next.view.lot = 1;
  next.view.round = next.view.lot_round = 3;
  next.view.lots[0].footprints.push({});
  assert.deepEqual(auctionFeedback(frame(), next).cues, ['extra', 'rescan']);
  assert.deepEqual(auctionFeedback(next, next).cues, []);
});

test('情报只取本人的新记录', () => {
  const now = frame();
  now.view.self.uses.push({lot_no: 1, result: {facts: [{}]}});
  assert.deepEqual(auctionFeedback(frame(), now).cues, ['item', 'intel']);
  assert.deepEqual(auctionFeedback(now, structuredClone(now)).cues, []);
});

test('成交后按实际扫描进度揭晓，回看和刷新不重放', () => {
  const start = frame(0);
  start.view.phase = 'reveal';
  start.view.lots[0] = {outcome: 'sold', pieces: [3, 1, 999].map((quality) => ({quality}))};
  start.scanning = true;
  assert.deepEqual(auctionFeedback(frame(), start).cues, ['sold', 'scan']);
  const mid = {...start, done: 2};
  assert.equal(auctionFeedback(start, mid).quality, 3);
  assert.equal(auctionFeedback(undefined, mid).quality, undefined);
  assert.equal(auctionFeedback(start, {...mid, viewing: true}).quality, undefined);
  const end = {...mid, done: 3, scanning: false};
  assert.deepEqual(auctionFeedback(mid, end), {cues: ['complete'], quality: 999, musicScale: 1});
  assert.equal(auctionFeedback(mid, {...end, finished: true}).quality, 999);
  assert.equal(auctionFeedback(end, end).quality, undefined);
});

test('最后一件在服务端结束后继续逐件播放，跳过时不补播', () => {
  const start = {...frame(0), finished: true, scanning: true};
  start.view.phase = '';
  start.view.lots[0] = {outcome: 'sold', pieces: [{quality: 2}, {quality: 7}]};
  assert.deepEqual(auctionFeedback(frame(), start).cues, ['sold', 'scan']);
  const mid = {...start, done: 1};
  assert.equal(auctionFeedback(start, mid).quality, 2);
  const end = {...mid, done: 2, scanning: false};
  assert.deepEqual(auctionFeedback(mid, end), {cues: ['complete'], quality: 7, musicScale: 1});
  assert.deepEqual(auctionFeedback(mid, {...end, skipped: true}), {cues: [], musicScale: 1});
  assert.deepEqual(auctionFeedback(end, end).cues, []);
});

test('自动结算跨过最后一件的出价阶段，直接播放开箱', () => {
  const last = {...frame(0), finished: true, scanning: true};
  last.view.lot = 2;
  last.view.phase = '';
  last.view.lots[1].outcome = 'unsold';
  assert.deepEqual(auctionFeedback(frame(), last).cues, ['unsold', 'scan']);
  assert.deepEqual(auctionFeedback(last, last).cues, []);
});

test('无出价资格、流拍和取消不播放成交音效', () => {
  const blocked = frame(3);
  blocked.view.self.can_bid = false;
  assert.deepEqual(auctionFeedback(frame(), blocked).cues, []);
  for (const outcome of ['unsold', 'cancelled']) {
    const now = frame(0);
    now.view.phase = 'reveal';
    now.view.lots[0].outcome = outcome;
    now.finished = outcome === 'cancelled';
    assert.deepEqual(auctionFeedback(frame(), now).cues, [outcome]);
    assert.deepEqual(auctionFeedback(now, now).cues, []);
  }
});

test('最后一件扫描完成后恢复音乐，已提交停止催促', () => {
  const now = frame(2);
  assert.ok(auctionFeedback(frame(), now).musicScale < 1);
  const submitted = frame(2);
  submitted.view.self.submitted = true;
  assert.equal(auctionFeedback(now, submitted).musicScale, 1);
  assert.ok(auctionFeedback(undefined, {...submitted, scanning: true}).musicScale < 1);
});

test('短回合只在后半段提醒，长回合最多提醒五秒', () => {
  for (const [duration, threshold] of [[5, 2], [7, 3], [10, 5], [120, 5]]) {
    const now = frame(threshold + 1);
    now.view.venue.round_seconds = duration;
    assert.deepEqual(auctionFeedback(frame(duration), now), {cues: [], musicScale: 1});
    const alert = auctionFeedback(now, {...now, seconds: threshold});
    assert.ok(alert.musicScale < 1);
    assert.deepEqual(alert.cues, [threshold <= 3 ? 'urgent' : 'tick']);
  }
});

test('最终扫描中途重连不补播，下一件揭晓时正常播放', () => {
  const snapshot = {...frame(0), finished: true};
  snapshot.view.phase = '';
  snapshot.view.lots[0] = {outcome: 'sold', pieces: [{quality: 9}, {quality: 3}]};
  snapshot.scanning = true;
  snapshot.done = scanProgressAt([500, 500], 10000, 0, 10800).done;
  assert.equal(snapshot.done, 1);
  assert.equal(auctionFeedback(undefined, snapshot).quality, undefined);
  const tick = {...snapshot, done: scanProgressAt([500, 500], 10000, 10900, 10800).done};
  assert.equal(auctionFeedback(snapshot, tick).quality, undefined);
  const next = {...tick, done: scanProgressAt([500, 500], 10000, 11000, 10800).done, scanning: false};
  assert.equal(auctionFeedback(tick, next).quality, 3);
});

test('换轮或切换阶段取消旧的延迟提示', (t) => {
  t.mock.timers.enable({apis: ['setTimeout']});
  const before = new AbortController();
  const after = new AbortController();
  const played = [];
  scheduleCue(before.signal, () => played.push('intel'));
  t.mock.timers.tick(100);
  before.abort();
  scheduleCue(after.signal, () => played.push('rescan'));
  t.mock.timers.tick(179);
  assert.deepEqual(played, []);
  t.mock.timers.tick(1);
  assert.deepEqual(played, ['rescan']);
});
