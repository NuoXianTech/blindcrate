import {useEffect, useState} from 'react';
import {Copy, KeyRound, LoaderCircle} from 'lucide-react';
import {nanoid} from 'nanoid';
import {ResourceSelect} from '@/components/form/ResourceSelect';
import {toast} from 'sonner';
import {ResourceScopeEditor} from '@/components/form/ResourceScopeEditor';
import {useResourceLoader, useSelection} from '@/components/form/use-resource-options';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Switch} from '@/components/ui/switch';
import {useCaptchaDialog} from '@/features/captcha';
import {CancelledError} from '@/hooks/use-submit';
import {AgentService, type AgentAccess} from '@/lib/services/agent';
import {toErrorMessage} from '@/lib/services/core';
import {readScope, type ResourceScope, type ScopeDraft} from '@/lib/services/options';
import {formatDateTime} from '@/lib/utils';
import {AgentGuide, ConnectionCheck} from './AgentConnection';
import {readLimits, type BudgetRow} from './agent-config';

function CopyField({label, value}: { label: string; value: string }) {
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success(`已复制${label}`);
    } catch {
      toast.error('请选中文本手动复制');
    }
  };
  return (
    <div className="flex min-w-0 items-center gap-2">
      <Input readOnly aria-label={label} value={value} onFocus={(e) => e.target.select()} className="min-w-0 font-mono text-xs" />
      <Button type="button" size="icon" variant="outline" aria-label={`复制${label}`} onClick={copy}><Copy /></Button>
    </div>
  );
}

export function AgentSettings() {
  const [data, setData] = useState<AgentAccess | null>(null);
  const [error, setError] = useState('');
  const [name, setName] = useState('');
  const [days, setDays] = useState('7');
  const [venues, setVenues] = useState<ScopeDraft>({mode: 'all'});
  const [budget, setBudget] = useState<(BudgetRow & {id: string})[]>([]);
  const [items, setItems] = useState<string[]>([]);
  const [useItems, setUseItems] = useState(false);
  const [pve, setPve] = useState(true);
  const [history, setHistory] = useState(false);
  const [ranked, setRanked] = useState(false);
  const [secret, setSecret] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<number | null>(null);
  const captcha = useCaptchaDialog('match');

  useEffect(() => {
    let cancelled = false;
    AgentService.list().then((result) => {
      if (!cancelled) setData(result);
    }).catch((err) => {
      if (!cancelled) setError(toErrorMessage(err));
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const load = useResourceLoader({audience: 'player', source: 'venue'});
  const itemLoad = useResourceLoader({audience: 'player', source: 'match_item'});
  const currencyLoad = useResourceLoader({audience: 'player', source: 'currency'});
  const itemNames = useSelection(itemLoad, undefined, data?.tokens.flatMap((t) => t.limits.items?.map(String) ?? []) ?? []);
  const currencyNames = useSelection(currencyLoad, undefined, data?.tokens.flatMap((t) => Object.keys(t.limits.daily_spend ?? {})) ?? []);
  const selected = data?.tokens.flatMap((token) => token.limits.venues.values ?? []) ?? [];
  const {labels, failed, retry} = useSelection(load, undefined, selected);
  const venueSummary = (scope: ResourceScope) => {
    if (scope.mode === 'all') return '管理员允许的所有地图';
    if (scope.mode === 'none') return '禁止所有地图';
    const names = scope.values?.map((code) => {
      if (!labels.has(code)) return failed ? code : '加载中…';
      return labels.get(code)?.label ?? `不可用（${code}）`;
    });
    return `${scope.mode === 'include' ? '仅允许' : '排除'} ${names?.join('、')}`;
  };

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p role="status" className="text-sm text-muted-foreground">正在读取密钥…</p>;

  const {tokens, settings} = data;
  const modes = [settings.pve && '人机', settings.ranked && '排位'].filter(Boolean);
  const url = `${window.location.origin}/api/v1/mcp`;
  const create = async (form: FormData) => {
    let limits;
    try {
      const scope = readScope(venues);
      if (!scope) throw new Error('请至少选择一张地图');
      limits = readLimits(form, settings.pve && pve, history, scope, budget, useItems ? items : []);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : '请检查密钥限制');
      return;
    }
    setBusy(true);
    try {
      const challenge = await captcha.verify(ranked ? 'ranked' : 'match');
      const result = await AgentService.create(name.trim(), Number(days), ranked, useItems, limits, challenge);
      setSecret(result.key);
      setData({...data, tokens: [result.token, ...tokens]});
      setName('');
      setRanked(false);
      setPve(true);
      setHistory(false);
      setUseItems(false);
      setBudget([]);
      setItems([]);
      setVenues({mode: 'all'});
      setConfirm(null);
    } catch (err) {
      if (!(err instanceof CancelledError)) toast.error(toErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (id: number) => {
    setBusy(true);
    try {
      await AgentService.revoke(id);
      setData({...data, tokens: tokens.filter((t) => t.id !== id)});
      setConfirm(null);
      toast.success('密钥已撤销');
    } catch (err) {
      toast.error(toErrorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex min-w-0 flex-col gap-4 text-sm">
      {settings.enabled && modes.length > 0 ? (
        <>
          <div className="grid min-w-0 gap-2">
            <h3 className="font-medium">MCP 地址 <span className="text-xs font-normal text-muted-foreground">v{data.version}</span></h3>
            <CopyField label="MCP 地址" value={url} />
            <p className="text-muted-foreground">开放{modes.join('、')}模式，每个账号每天最多 {settings.daily_limit} 局。</p>
            {settings.venue_mode === 'none' && <p className="text-muted-foreground">管理员已禁止智能体进入所有地图。</p>}
            <AgentGuide url={url} />
          </div>
          {secret ? (
            <div className="grid min-w-0 gap-2 border-l-2 border-primary pl-3" role="status">
              <h3 className="font-medium">密钥只显示这一次</h3>
              <p className="text-muted-foreground">复制到客户端的 Bearer 令牌配置中，切换标签或关闭窗口后无法再查看。</p>
              <CopyField label="密钥" value={secret} />
              <ConnectionCheck secret={secret} />
              <Button variant="outline" onClick={() => setSecret('')}>已保存，隐藏密钥</Button>
            </div>
          ) : (
            <form className="grid min-w-0 gap-3 border-t pt-4" onSubmit={(e) => {
              e.preventDefault();
              void create(new FormData(e.currentTarget));
            }}>
              <div className="flex gap-2">
                <Input aria-label="密钥名称" placeholder="密钥名称，如 Codex" maxLength={48} value={name} disabled={busy} onChange={(e) => setName(e.target.value)} />
                <Select value={days} onValueChange={setDays} disabled={busy}>
                  <SelectTrigger aria-label="有效期"><SelectValue /></SelectTrigger>
                  <SelectContent>{['1', '7', '30', '90'].map((d) => <SelectItem key={d} value={d}>{d} 天</SelectItem>)}</SelectContent>
                </Select>
              </div>
              {settings.pve && (
                <div className="flex items-center justify-between">
                  <Label htmlFor="allow-agent-pve">允许参加人机对局</Label>
                  <Switch id="allow-agent-pve" checked={pve} disabled={busy} onCheckedChange={setPve} />
                </div>
              )}
              <div className="flex items-center justify-between">
                <Label htmlFor="allow-agent-items">允许消耗对局道具</Label>
                <Switch id="allow-agent-items" checked={useItems} disabled={busy} onCheckedChange={setUseItems} />
              </div>
              {settings.ranked && (
                <div className="flex items-center justify-between">
                  <Label htmlFor="allow-agent-ranked">允许参加真人排位</Label>
                  <Switch id="allow-agent-ranked" checked={ranked} disabled={busy} onCheckedChange={setRanked} />
                </div>
              )}
              <div className="flex items-center justify-between">
                <Label htmlFor="allow-agent-history">允许查看手动与其他密钥的战绩</Label>
                <Switch id="allow-agent-history" checked={history} disabled={busy} onCheckedChange={setHistory} />
              </div>
              <div className="grid min-w-0 gap-2">
                <Label htmlFor="agent-venues">允许的地图</Label>
                <ResourceScopeEditor id="agent-venues" label="允许的地图" noun="地图" audience="player" source="venue"
                  value={venues} onChange={setVenues} disabled={busy} />
                <p className="text-xs text-muted-foreground">密钥只能在管理员允许的地图范围内使用，此限制也适用于战绩查询。</p>
              </div>
              <details className="rounded-md border p-3">
                <summary className="cursor-pointer font-medium">局数、预算与使用范围</summary>
                <fieldset disabled={busy} className="mt-3 grid min-w-0 gap-3">
                  <p className="text-xs text-muted-foreground">留空沿用账号和地图限制。金额均填货币最小单位。</p>
                  <div className="grid grid-cols-2 gap-2">
                    <Label className="grid gap-2">每日局数
                      <Input name="games" type="number" min={1} max={settings.daily_limit} placeholder={`最多 ${settings.daily_limit}`} />
                    </Label>
                    <Label className="grid gap-2">单局带入上限
                      <Input name="carry" type="number" min={1} placeholder="不限" />
                    </Label>
                  </div>
                  <div className="grid min-w-0 gap-2">
                    <span className="font-medium">每日预算</span>
                    {budget.map((row, index) => (
                      <div key={row.id} className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-2">
                        <ResourceSelect audience="player" source="currency" placeholder="选择货币" value={row.currency}
                          disabled={busy} onChange={(currency) => setBudget(budget.map((b) => b === row ? {...b, currency} : b))} />
                        <Input inputMode="numeric" aria-label={`第 ${index + 1} 项预算金额`} placeholder="金额" value={row.amount}
                          onChange={(e) => setBudget(budget.map((b) => b === row ? {...b, amount: e.target.value} : b))} />
                        <Button type="button" variant="ghost" size="sm" onClick={() => setBudget(budget.filter((b) => b !== row))}>移除</Button>
                      </div>
                    ))}
                    <Button type="button" variant="outline" size="sm" disabled={busy || budget.length >= 64}
                      onClick={() => setBudget([...budget, {id: nanoid(), currency: '', amount: ''}])}>添加货币预算</Button>
                  </div>
                  <p className="text-xs leading-5 text-muted-foreground">不添加则不限预算。设置后只能花费列出的货币，金额为 0 表示禁止支出。开局时须够带入资金和入场费，结算后按实际支出计入开局当天。</p>
                  {useItems && (
                    <div className="grid min-w-0 gap-2">
                      <Label htmlFor="agent-items">允许消耗的对局道具</Label>
                      <ResourceSelect id="agent-items" multiple audience="player" source="match_item" max={256}
                        placeholder="不限制道具种类" value={items} onChange={setItems} disabled={busy} />
                    </div>
                  )}
                </fieldset>
              </details>
              <div className="space-y-1 border-l-2 border-primary/40 pl-3 leading-6 text-muted-foreground">
                <p>智能体可用你的账号竞拍，按地图规则支付入场代价和成交价，拍得的藏品进入你的背包。智能体可查看余额和段位。</p>
                <p>人机模式与手动游玩共用收益额度。达到地图或全局上限后转为练习局，仍计入每日局数。</p>
                {ranked && <p className="font-medium text-foreground">排位会影响你的段位分，挂机可能导致禁赛。</p>}
              </div>
              <Button type="submit" disabled={busy || !name.trim() || tokens.length >= 10 || (!(settings.pve && pve) && !ranked)}>
                {busy ? <LoaderCircle className="animate-spin" /> : <KeyRound />}
                {tokens.length >= 10 ? '已达到 10 个密钥上限' : '创建密钥'}
              </Button>
            </form>
          )}
        </>
      ) : <p className="text-muted-foreground">管理员暂未开放智能体接入。</p>}
      {tokens.length > 0 && (
        <section className="divide-y border-t">
          <h3 className="py-3 font-medium">有效密钥</h3>
          {(failed || itemNames.failed || currencyNames.failed) && (
            <Button type="button" variant="ghost" size="xs" onClick={() => {
              retry();
              itemNames.retry();
              currencyNames.retry();
            }}>资源名称加载失败，点击重试</Button>
          )}
          {tokens.map((t) => (
            <div key={t.id} className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 space-y-1">
                <p className="break-all font-medium">{t.name}</p>
                <div className="break-all text-xs leading-5 text-muted-foreground">
                  <p>{[!t.limits.disable_pve && '人机', t.ranked && '排位', t.use_items && '可用道具', t.limits.history && '账号战绩'].filter(Boolean).join(' · ')}</p>
                  {t.limits.daily_games > 0 && <p>每天最多 {t.limits.daily_games} 局</p>}
                  {t.limits.max_carry > 0 && <p>单局带入上限 {t.limits.max_carry}</p>}
                  {t.limits.daily_spend && <p>每日预算 {Object.entries(t.limits.daily_spend).map(([code, n]) => `${currencyNames.labels.get(code)?.label ?? code} ${n}`).join('、')}</p>}
                  <p>地图 · {venueSummary(t.limits.venues)}</p>
                  {!!t.limits.items?.length && <p>道具 {t.limits.items.map((id) => itemNames.labels.get(String(id))?.label ?? `#${id}`).join('、')}</p>}
                </div>
                <p className="text-xs text-muted-foreground">{formatDateTime(t.expires_at)} 到期</p>
                <p className="text-xs text-muted-foreground">{t.last_used_at ? `上次使用 ${formatDateTime(t.last_used_at)}` : '尚未使用'}</p>
              </div>
              {confirm === t.id ? (
                <div className="flex gap-2">
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => setConfirm(null)}>取消</Button>
                  <Button size="sm" variant="destructive" disabled={busy} onClick={() => void revoke(t.id)}>确认撤销</Button>
                </div>
              ) : <Button size="sm" variant="outline" disabled={busy || !!secret} onClick={() => setConfirm(t.id)}>撤销</Button>}
            </div>
          ))}
        </section>
      )}
      {captcha.dialog}
    </div>
  );
}
