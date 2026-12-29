import {test} from 'node:test';
import assert from 'node:assert/strict';
import {clientConfig, readLimits} from './agent-config.ts';

test('limits preserve explicit zero budgets and reject unsafe input', () => {
  const data = new FormData();
  data.set('budget', 'coin=100，gem=0');
  data.set('items', '2, 7');
  const venues = {mode: 'include', values: ['dock', 'yard']};
  const limits = readLimits(data, false, true, venues);
  assert.deepEqual(limits.daily_spend, {coin: 100, gem: 0});
  assert.deepEqual(limits.items, [2, 7]);
  assert.deepEqual(limits.venues, venues);
  assert.ok(limits.disable_pve && limits.history);
  for (const value of ['coin=-1', 'coin=1,coin=2', 'coin=9007199254740992', '，', 'coin=']) {
    data.set('budget', value);
    assert.throws(() => readLimits(data, true, false, venues));
  }
});

test('client examples reference local credentials', () => {
  const url = 'https://game.example/api/v1/mcp';
  assert.match(clientConfig('Codex', url), /--bearer-token-env-var BLINDCRATE_TOKEN/);
  const config = (name) => JSON.parse(clientConfig(name, url)).mcpServers.blindcrate;
  assert.equal(config('Claude Code').headers.Authorization, 'Bearer ${BLINDCRATE_TOKEN}');
  assert.equal(config('Cursor').headers.Authorization, 'Bearer ${env:BLINDCRATE_TOKEN}');
});
