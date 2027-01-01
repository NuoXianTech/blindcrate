import {test} from 'node:test';
import assert from 'node:assert/strict';
import {capabilitySummary, clientConfig, readLimits} from './agent-config.ts';

test('limits preserve explicit zero budgets and reject unsafe input', () => {
  const data = new FormData();
  const rows = [{currency: 'coin', amount: '100'}, {currency: 'gem', amount: '0'}];
  const venues = {mode: 'include', values: ['dock', 'yard']};
  const limits = readLimits(data, false, true, venues, rows, ['2', '7']);
  assert.deepEqual(limits.daily_spend, {coin: 100, gem: 0});
  assert.deepEqual(limits.items, [2, 7]);
  assert.deepEqual(limits.venues, venues);
  assert.ok(limits.disable_pve && limits.history);
  const parse = (budget, items = []) => readLimits(data, true, false, venues, budget, items);
  for (const value of ['-1', '9007199254740992', '1.2', '']) {
    assert.throws(() => parse([{currency: 'coin', amount: value}]));
  }
  assert.throws(() => parse([{currency: '', amount: '1'}]));
  assert.throws(() => parse([...rows, rows[0]]));
  for (const ids of [['2', '2'], ['0'], ['9007199254740992']]) assert.throws(() => parse([], ids));
  assert.deepEqual(parse([]).daily_spend, {});
  assert.deepEqual(parse([]).items, []);
});

test('client examples reference local credentials', () => {
  const url = 'https://game.example/api/v1/mcp';
  assert.match(clientConfig('Codex', url), /--bearer-token-env-var BLINDCRATE_TOKEN/);
  const config = (name) => JSON.parse(clientConfig(name, url)).mcpServers.blindcrate;
  assert.equal(config('Claude Code').headers.Authorization, 'Bearer ${BLINDCRATE_TOKEN}');
  assert.equal(config('Cursor').headers.Authorization, 'Bearer ${env:BLINDCRATE_TOKEN}');
});

test('connection check reports only effective permissions and rejects incomplete replies', () => {
  const data = {
    pve: false, ranked: false, use_items: false, account_history: false, venue_mode: 'all',
    checkin: false, claim_mail: false, claim_missions: true, buy_shop: false, sell_collectibles: true,
  };
  assert.deepEqual(capabilitySummary({structuredContent: {...data, checkin: true, claim_mail: true}}),
      ['每日签到', '领取邮件奖励', '领取任务奖励', '出售藏品']);
  assert.deepEqual(capabilitySummary({structuredContent: data}), ['领取任务奖励', '出售藏品']);
  assert.deepEqual(capabilitySummary({structuredContent: {...data, claim_missions: false, sell_collectibles: false}}), []);
  for (const invalid of [null, {}, {isError: true, structuredContent: data}, {structuredContent: {pve: true}},
    {structuredContent: {...data, buy_shop: 'false'}}]) {
    assert.throws(() => capabilitySummary(invalid));
  }
});
