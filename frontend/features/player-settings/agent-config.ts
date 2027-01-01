import type {AgentAutomation, AgentLimits} from '@/lib/services/agent';

function amount(value: string, label: string, min = 1) {
  const n = Number(value);
  if (!/^\d+$/.test(value) || !Number.isSafeInteger(n) || n < min) throw new Error(`${label}请填写不小于 ${min} 的整数`);
  return n;
}

export type BudgetRow = {currency: string; amount: string};

export function readLimits(data: FormData, pve: boolean, history: boolean, venues: AgentLimits['venues'],
    rows: BudgetRow[], selected: string[]): Omit<AgentLimits, keyof AgentAutomation> {
  const get = (name: string) => String(data.get(name) ?? '').trim();
  const budget = new Map<string, number>();
  if (rows.length > 64 || selected.length > 256) throw new Error('最多设置 64 种货币和 256 种道具');
  for (const row of rows) {
    if (!row.currency) throw new Error('请选择预算货币');
    if (budget.has(row.currency)) throw new Error('每种货币只能设置一次预算');
    budget.set(row.currency, amount(row.amount, '预算', 0));
  }
  const items = selected.map((id) => amount(id, '道具编号'));
  if (new Set(items).size !== items.length) throw new Error('请勿重复选择道具');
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
