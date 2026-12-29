import type {Condition, ConditionCatalog, ConditionFact, ConditionLeaf, GroupOp} from '@/lib/services/condition';

// JSON 模式保留原文。表单提交始终读取当前草稿，包括尚未切回可视化的修改。
export type ConditionDraft = Condition | string;
export const emptyCatalog: ConditionCatalog = {facts: [], max_depth: 0, max_nodes: 0, max_children: 0, max_bytes: 0};
export const groups: Record<GroupOp, string> = {
  and: '全部满足', or: '任一满足', not: '取反', none: '均不满足', at_least: '至少满足', at_most: '至多满足', exactly: '恰好满足',
};
export const operators: Record<string, string> = {
  eq: '等于', ne: '不等于', gte: '≥', gt: '>', lt: '<', lte: '≤', between: '介于（含边界）',
  before: '早于', after: '晚于', in: '属于', not_in: '不属于', contains: '包含', contains_any: '包含任一', contains_all: '包含全部',
};
export const counted = (op: string) => ['at_least', 'at_most', 'exactly'].includes(op);
export const multiple = (op: string) => ['in', 'not_in', 'contains_any', 'contains_all'].includes(op);
export const numeric = (f: ConditionFact) => f.kind === 'integer' || f.kind === 'money';

export function conditionCount(node: Condition): number {
  return 'fact' in node ? 1 : node.children.reduce((n, c) => n + conditionCount(c), 0);
}

export function conditionText(node: Condition, catalog: ConditionCatalog): string {
  if ('op' in node) {
    if (!node.children.length) return '不限';
    const label = groups[node.op] + (node.count === undefined ? '' : ` ${node.count} 项`);
    return `${label}（${node.children.map((c) => conditionText(c, catalog)).join('；')}）`;
  }
  const fact = catalog.facts.find((f) => f.key === node.fact);
  const params = Object.entries(node.params ?? {}).flatMap(([key, value]) => {
    if (String(value) === '') return [];
    const field = fact?.fields.find((f) => f.key === key);
    const labels = [value].flat().map((v) => field?.options?.find((o) => o.value === String(v))?.label ?? String(v));
    return [`${field?.label ?? key}·${labels.join('、')}`];
  });
  const values = [node.value].flat().map((v) => {
    if (typeof v === 'boolean') return v ? '是' : '否';
    if (node.fact === 'stats.win_rate' && typeof v === 'number') return `${v / 100}%`;
    return String(v) + (fact?.kind === 'money' ? '（最小单位）' : '');
  });
  return [params.join(' / '), fact?.label ?? node.fact, operators[node.operator], values.join(node.operator === 'between' ? ' 至 ' : '、')].filter(Boolean).join(' ');
}

export function integerInput(text: string): number | string {
  const n = Number(text);
  return Number.isSafeInteger(n) && String(n) === text ? n : text;
}

export function newLeaf(f?: ConditionFact, operator = f?.operators.includes('gte') ? 'gte' : f?.operators[0] ?? ''): ConditionLeaf {
  const initial = !f ? '' : numeric(f) ? 1 : f.kind === 'boolean' ? true : f.choices?.[0] ?? '';
  const value = operator === 'between' ? [String(initial), String(initial)].map(integerInput) :
    multiple(operator) ? [String(initial)] : initial;
  const params = Object.fromEntries((f?.fields ?? []).flatMap((field) => {
    if (!field.default) return [];
    const v = field.type === 'int' ? integerInput(field.default) : field.type === 'bool' ? field.default === 'true' : field.default;
    return [[field.key, v]];
  }));
  return {fact: f?.key ?? '', operator, value, ...(Object.keys(params).length && {params})};
}

function ensure(ok: unknown, message: string): asserts ok {
  if (!ok) throw new Error(message);
}

function object(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

function only(v: Record<string, unknown>, keys: string[], path: string) {
  for (const key of Object.keys(v)) ensure(keys.includes(key), `${path} 存在未知字段 ${key}`);
}

// 原生 JSON.parse 会覆盖重名字段并舍入大数。语法通过后再检查原始键和数字字面量。
function parseJSON(source: string): unknown {
  const data: unknown = JSON.parse(source);
  const stack: Set<string>[] = [];
  for (const [token] of source.matchAll(/"(?:\\.|[^"\\])*"\s*:?|[{}]|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g)) {
    if (token === '{') stack.push(new Set());
    else if (token === '}') stack.pop();
    else if (token.endsWith(':')) {
      const key: string = JSON.parse(token.slice(0, -1));
      const keys = stack[stack.length - 1];
      ensure(!keys.has(key), `重复字段 ${key}`);
      keys.add(key);
    } else if (!token.startsWith('"')) {
      ensure(typeof integerInput(token) === 'number', '请使用十进制整数，超出安全范围的整数需加双引号');
    }
  }
  return data;
}

function integer(v: unknown, unsigned = false): v is string | number {
  if (typeof v === 'number') return Number.isSafeInteger(v) && (!unsigned || v > 0);
  if (typeof v !== 'string' || !/^-?[1-9]\d{0,18}$/.test(v) || Number.isSafeInteger(Number(v))) return false;
  const n = BigInt(v);
  return n === BigInt.asIntN(64, n) && (!unsigned || n > 0);
}

function time(v: unknown): v is string {
  return typeof v === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(v) && Number.isFinite(Date.parse(v));
}

function validateParams(f: ConditionFact, p: Record<string, unknown>, path: string) {
  only(p, f.fields.map((field) => field.key), path);
  for (const field of f.fields) {
    const v = p[field.key];
    const label = `${path} · ${field.label}`;
    if (v === undefined || v === '' && field.type === 'string') {
      ensure(!field.required, `${label} 不能为空`);
      continue;
    }
    const list = field.type.endsWith('_list');
    const values: unknown[] = list && Array.isArray(v) ? v : [v];
    ensure(list === Array.isArray(v) && values.length <= 32 && (!field.required || values.length) &&
      new Set(values).size === values.length, `${label} 列表无效或有重复值`);
    for (const value of values) {
      ensure(field.type.startsWith('int') ? integer(value, field.key === 'item_id') :
        field.type === 'bool' ? typeof value === 'boolean' : typeof value === 'string', `${label} 类型错误`);
      if (field.input === 'datetime') ensure(time(value), `${label} 需为带时区的时间`);
      if (['select', 'multiselect'].includes(field.input)) {
        ensure(field.options?.some((o) => o.value === String(value)), `${label} 找不到选项 ${value}`);
      }
    }
  }
  if (f.key === 'time.window') {
    const {starts_at: start, ends_at: end, weekdays, from, to} = p;
    ensure(start || end || Array.isArray(weekdays) && weekdays.length || from || to, `${path} 请设置时间限制`);
    if (time(start) && time(end)) ensure(Date.parse(start) < Date.parse(end), `${path} 结束时间需晚于开始时间`);
    const clock = /^([01]\d|2[0-3]):[0-5]\d$/;
    if (from || to) {
      ensure(clock.test(String(from)) && (clock.test(String(to)) || to === '24:00') && from !== to,
          `${path} 每天起止时间需成对填写且不同，格式为 HH:mm`);
    }
  }
}

function validateValue(f: ConditionFact, op: string, value: unknown, path: string) {
  const range = op === 'between';
  const list = multiple(op);
  const values: unknown[] = Array.isArray(value) ? value : [value];
  ensure((range || list) === Array.isArray(value), `${path} 目标值类型错误`);
  if (list) ensure(values.length && values.length <= 32 && new Set(values).size === values.length, `${path} 请选择 1 至 32 个不同的值`);
  for (const v of values) {
    if (numeric(f)) ensure(integer(v), `${path} 请输入 64 位整数，仅超出安全范围时使用字符串`);
    else if (f.kind === 'timestamp') ensure(time(v), `${path} 请输入带时区的 RFC3339 时间`);
    else if (f.kind === 'boolean') ensure(typeof v === 'boolean', `${path} 请选择是或否`);
    else ensure(typeof v === 'string' && v && [...v].length <= 256 && (f.kind !== 'enum' || f.choices?.includes(v)), `${path} 目标值无效`);
  }
  if (range) {
    const order = (v: unknown) => numeric(f) ? BigInt(String(v)) : Date.parse(String(v));
    ensure(values.length === 2 && order(values[0]) <= order(values[1]), `${path} 需要两个有序的边界值`);
  }
}

export function validateCondition(draft: ConditionDraft, catalog: ConditionCatalog): Condition {
  const data: unknown = typeof draft === 'string' ? parseJSON(draft) : draft;
  let nodes = 0;
  function visit(v: unknown, depth: number, path: string): asserts v is Condition {
    ensure(depth <= catalog.max_depth && ++nodes <= catalog.max_nodes, `${path} 最多 ${catalog.max_depth} 层、${catalog.max_nodes} 个节点`);
    ensure(object(v), `${path} 需要一个条件对象`);
    if ('op' in v) {
      const {op, children, count} = v;
      ensure(typeof op === 'string' && Object.hasOwn(groups, op), `${path} 未知分组方式`);
      only(v, counted(op) ? ['op', 'children', 'count'] : ['op', 'children'], path);
      ensure(Array.isArray(children) && children.length <= catalog.max_children, `${path} 每组最多 ${catalog.max_children} 项`);
      ensure(children.length || depth === 1 && op === 'and', `${path} 请添加子条件`);
      ensure(op !== 'not' || children.length === 1, `${path} 取反只能有一项`);
      if (counted(op)) {
        ensure(typeof count === 'number' && Number.isInteger(count) && count >= (op === 'at_least' ? 1 : 0) &&
        count <= children.length, `${path} 满足数量超出范围`);
      }
      children.forEach((child, i) => visit(child, depth + 1, `${path}.${i + 1}`));
    } else {
      only(v, ['fact', 'operator', 'value', 'params'], path);
      const fact = catalog.facts.find((f) => f.key === v.fact);
      ensure(fact, `${path} 请选择有效条件 ${v.fact ?? ''}`);
      ensure(typeof v.operator === 'string' && fact.operators.includes(v.operator), `${path} 不支持该比较方式`);
      ensure(v.params === undefined || object(v.params), `${path} 参数需为对象`);
      validateParams(fact, v.params ?? {}, path);
      validateValue(fact, v.operator, v.value, path);
    }
  }
  visit(data, 1, '条件');
  ensure(new TextEncoder().encode(JSON.stringify(data)).length <= catalog.max_bytes, `条件超过 ${catalog.max_bytes} 字节`);
  return data;
}
