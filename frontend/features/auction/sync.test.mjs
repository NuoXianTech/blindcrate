import {test} from 'node:test';
import assert from 'node:assert/strict';
import {auctionSync} from './sync.ts';

test('任一路先结束都允许离开，补齐另一份快照后停止拉取', () => {
  const playing = {version: 2, status: 'playing'};
  for (const status of ['finished', 'cancelled']) {
    const end = {version: 3, status};
    for (const older of [playing, null]) {
      assert.deepEqual(auctionSync(end, older), {status, outOfSync: true});
      assert.deepEqual(auctionSync(older, end), {status, outOfSync: true});
    }
    assert.deepEqual(auctionSync(end, end), {status, outOfSync: false});
  }
});

test('两路版本一致时无需补拉，拍品切换途中可检测到漏推', () => {
  const reveal = {version: 2, status: 'playing'};
  const bidding = {version: 3, status: 'playing'};
  assert.deepEqual(auctionSync(null, null), {status: '', outOfSync: false});
  assert.deepEqual(auctionSync(reveal, reveal), {status: 'playing', outOfSync: false});
  assert.deepEqual(auctionSync(reveal, bidding), {status: 'playing', outOfSync: true});
});
