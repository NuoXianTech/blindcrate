import type {AgentLimits} from '@/lib/services/agent';

function amount(value: string, label: string, min = 1) {
  const n = Number(value);
  if (!/^\d+$/.test(value) || !Number.isSafeInteger(n) || n < min) throw new Error(`${label}请填写不小于 ${min} 的整数`);
  return n;
}

export function readLimits(data: FormData, pve: boolean, history: boolean): AgentLimits {
  const get = (name: string) => String(data.get(name) ?? '').trim();
  const list = (name: string) => get(name) ? get(name).split(/[,，\s]+/).filter(Boolean) : [];
  const budget = new Map<string, number>();
  for (const entry of list('budget')) {
    const pair = entry.split('=');
    if (pair.length !== 2 || !pair[0] || budget.has(pair[0])) throw new Error('每日预算请按 货币代码=金额 填写，每种货币只填一次');
    budget.set(pair[0], amount(pair[1], '预算', 0));
  }
  const venues = list('venues');
  const items = list('items').map((s) => amount(s, '道具编号'));
  if ((get('budget') && !budget.size) || (get('venues') && !venues.length) || (get('items') && !items.length)) {
    throw new Error('请填写有效的限制，或将输入框留空');
  }
  return {
    disable_pve: !pve,
    daily_games: get('games') ? amount(get('games'), '每日局数') : 0,
    max_carry: get('carry') ? amount(get('carry'), '带入上限') : 0,
    daily_spend: Object.fromEntries(budget),
    venues,
    items,
    history,
  };
}

export function clientConfig(client: string, url: string) {
  if (client === 'Codex') return `codex mcp add blindcrate --url "${url}" --bearer-token-env-var BLINDCRATE_TOKEN`;
  const claude = client === 'Claude Code';
  const headers = {Authorization: claude ? 'Bearer ${BLINDCRATE_TOKEN}' : 'Bearer ${env:BLINDCRATE_TOKEN}'};
  return JSON.stringify({mcpServers: {blindcrate: {type: claude ? 'http' : undefined, url, headers}}}, null, 2);
}
