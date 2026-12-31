import {test} from 'node:test';
import assert from 'node:assert/strict';
import {clientConfig, readLimits} from './agent-config.ts';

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
