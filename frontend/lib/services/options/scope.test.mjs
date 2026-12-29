import assert from 'node:assert/strict';
import {test} from 'node:test';
import {MAX_SCOPE_VALUES, readScope} from './scope.ts';

test('only explicit, complete scopes can be submitted', () => {
  for (const mode of ['all', 'none']) {
    assert.deepEqual(readScope({mode}), {mode});
    assert.equal(readScope({mode, values: []}), null);
  }
  for (const mode of ['include', 'exclude']) {
    for (const values of [[], [''], [' dock'], ['dock', 'dock']]) {
      assert.equal(readScope({mode, values}), null);
    }
    const values = ['18446744073709551615', 'dock'];
    const scope = readScope({mode, values});
    assert.deepEqual(scope, {mode, values});
    values.pop();
    assert.equal(scope.values.length, 2);
  }
  assert.equal(readScope({mode: 'unknown'}), null);
});

test('resource limit applies to the whole selection across pages', () => {
  const values = Array.from({length: MAX_SCOPE_VALUES}, (_, i) => String(i + 1));
  assert.ok(readScope({mode: 'include', values}));
  assert.equal(readScope({mode: 'exclude', values: [...values, 'extra']}), null);
});
