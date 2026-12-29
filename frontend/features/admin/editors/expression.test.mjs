import assert from 'node:assert/strict';
import test from 'node:test';
import {conditionCount, conditionText, integerInput, newLeaf, validateCondition} from './expression.ts';
import {depth, move, nodeCount, replace} from './condition-tree.ts';

const venue = {key: 'venue', label: '地图', type: 'string', input: 'select', options: [{value: 'dock', label: '码头'}]};
const fact = {key: 'stats.wins', label: '胜利次数', kind: 'integer', operators: ['gte', 'between'], fields: [venue]};
const catalog = {facts: [fact], max_children: 32, max_depth: 6, max_nodes: 256, max_bytes: 65536};
const leaf = {...newLeaf(fact), params: {venue: 'dock'}, value: 3};
const group = {op: 'and', children: [leaf]};
const read = (draft) => validateCondition(draft, catalog);

test('指定地图的游玩次数和获胜次数必须选择地图', () => {
  for (const key of ['venue.matches', 'venue.wins']) {
    const metric = {...fact, key, fields: [{...venue, required: true}]};
    const options = {...catalog, facts: [metric]};
    const draft = newLeaf(metric);
    assert.throws(() => validateCondition(draft, options), /地图/);
    const selected = {...draft, params: {venue: 'dock'}, value: 5};
    assert.deepEqual(validateCondition(JSON.stringify(selected), options), selected);
  }
});

test('地图条件支持单节点及组合，JSON 往返保留顺序和数值', () => {
  const large = {...leaf, value: integerInput('9223372036854775807')};
  assert.deepEqual(read(JSON.stringify(leaf)), leaf);
  assert.match(conditionText(leaf, catalog), /码头.*胜利次数.*3/);
  for (const op of ['and', 'or', 'none', 'at_least', 'at_most', 'exactly']) {
    const node = {op, children: [leaf, large], ...(op.includes('_') || op === 'exactly' ? {count: 1} : {})};
    assert.deepEqual(read(JSON.stringify(node)), node);
    assert.equal(conditionCount(node), 2);
  }
  assert.equal(read({op: 'not', children: [leaf]}).op, 'not');
  assert.equal(conditionCount(read({op: 'and', children: []})), 0);
});

test('拒绝旧结构、重复键、错误引用和不精确的整数', () => {
  for (const raw of ['[]', 'null', '{"root":{}}', '{"op":"or","\\u006fp":"and","children":[]}',
    {...leaf, params: {venue: 'absent'}}, {...leaf, params: {extra: true}}, {...leaf, value: '3'},
    {...leaf, value: '9223372036854775808'}, JSON.stringify({...leaf, value: 3}).replace('"value":3', '"value":9007199254740993'),
    {...leaf, operator: 'between', value: [5, 2]}, {...leaf, operator: 'eq'}]) {
    assert.throws(() => read(raw));
  }
});

test('分组和目录限制与保存校验一致', () => {
  for (const invalid of [{...group, count: 1}, {...group, op: 'not', children: [leaf, leaf]},
    {...group, op: 'at_least', count: 0}, {...group, op: 'exactly', count: 2}, {...group, children: [{op: 'and', children: []}]}]) {
    assert.throws(() => read(invalid));
  }
  for (const limit of ['max_children', 'max_depth', 'max_nodes', 'max_bytes']) {
    assert.throws(() => validateCondition({...group, children: [leaf, leaf]}, {...catalog, [limit]: 1}));
  }
});

test('必填货币默认值写入草稿', () => {
  const currency = {...venue, key: 'currency', required: true, default: 'gold', options: [{value: 'gold'}]};
  const money = {...fact, kind: 'money', fields: [currency]};
  assert.deepEqual(validateCondition(newLeaf(money), {...catalog, facts: [money]}).params, {currency: 'gold'});
});

test('跨组移动只转移一份，禁止形成循环，删除根恢复不限', () => {
  const other = {...leaf, value: 5};
  const target = {op: 'or', children: [other]};
  const root = {op: 'and', children: [group, target]};
  assert.equal(move(root, group, group, 0), null);
  const moved = move(root, leaf, target, 0);
  assert.deepEqual(moved.children[1].children, [leaf, other]);
  assert.equal(moved.children[0].children.length, 0);
  assert.equal(nodeCount(moved), nodeCount(root));
  assert.equal(depth(moved), 3);
  assert.deepEqual(replace(root, root, null), {op: 'and', children: []});
  assert.equal(root.children[0].children[0], leaf);
});
