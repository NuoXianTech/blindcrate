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
import {AgentService, type AgentAccess, type AgentPermissions, type AgentToken} from '@/lib/services/agent';
import {ApiError, toErrorMessage} from '@/lib/services/core';
import {readScope, type ResourceScope, type ScopeDraft} from '@/lib/services/options';
import {formatDateTime} from '@/lib/utils';
import {AgentGuide, ConnectionCheck} from './AgentConnection';
import {readLimits, type BudgetRow} from './agent-config';

const automationOptions = [
  {key: 'checkin', label: '每日签到', hint: '代为签到并领取当天奖励。'},
  {key: 'claim_mail', label: '领取邮件奖励', hint: '可查看和领取附件，无法查看邮件正文。领取后邮件会标为已读。'},
  {key: 'claim_missions', label: '领取任务奖励', hint: '领取已完成任务的奖励。'},
  {key: 'buy_shop', label: '购买商店商品', hint: '允许用余额购买商品和道具，与对局共用每日预算。不会消耗背包物品。'},
  {key: 'sell_collectibles', label: '出售藏品', hint: '遵守游戏设置中的收藏保护。关闭保护后可出售最后一件，智能体不能修改此设置。'},
] as const;

function verificationHint(settings: AgentAccess['settings'], key: typeof automationOptions[number]['key']) {
  if (key === 'checkin' && settings.checkin_requires_captcha) return '当前需人机验证，请手动签到。若保留授权，验证关闭后智能体即可签到。';
  if (key === 'claim_missions' && settings.mission_requires_captcha) return '当前需人机验证，请手动领取。若保留授权，验证关闭后智能体即可领取。';
  if (key === 'buy_shop' && settings.shop_requires_captcha) return '当前需人机验证，请手动购买。若保留授权，验证关闭后智能体即可购买。';
  return '';
}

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
  const [editing, setEditing] = useState<AgentToken | null>(null);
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
  const available = settings.enabled && (modes.length > 0 || automationOptions.some(({key}) => settings[key]));
  const url = `${window.location.origin}/api/v1/mcp`;
  const handleFailure = async (err: unknown) => {
    if (err instanceof CancelledError) return;
    toast.error(toErrorMessage(err));
    if (err instanceof ApiError && (err.status === 409 || err.status === 404)) {
      try {
        setData(await AgentService.list());
        setEditing(null);
        setConfirm(null);
      } catch (refreshError) {
        toast.error(toErrorMessage(refreshError));
      }
    }
  };

  const save = async (permissions: AgentPermissions, days: number) => {
    setBusy(true);
    try {
      const challenge = await captcha.verify(permissions.ranked ? 'ranked' : 'match');
      if (editing) {
        const updated = await AgentService.update(editing, {permissions}, challenge);
        setData({...data, tokens: tokens.map((t) => t.id === updated.id ? updated : t)});
        setEditing(null);
        toast.success(updated.paused ? '权限已保存，密钥仍处于暂停状态' : '密钥权限已更新');
      } else {
        const result = await AgentService.create(permissions.name, days, permissions.ranked, permissions.use_items, permissions.limits, challenge);
        setSecret(result.key);
        setData({...data, tokens: [result.token, ...tokens]});
      }
      setConfirm(null);
    } catch (err) {
      await handleFailure(err);
    } finally {
      setBusy(false);
    }
  };

  const togglePause = async (token: AgentToken) => {
    setBusy(true);
    try {
      const challenge = token.paused ? await captcha.verify(token.ranked ? 'ranked' : 'match') : undefined;
      const updated = await AgentService.update(token, {paused: !token.paused}, challenge);
      setData({...data, tokens: tokens.map((t) => t.id === updated.id ? updated : t)});
      toast.success(updated.paused ? '密钥已暂停，已开局的对局仍会继续' : '密钥已恢复');
    } catch (err) {
      await handleFailure(err);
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
      {available ? (
        <>
          <div className="grid min-w-0 gap-2">
            <h3 className="font-medium">MCP 地址 <span className="text-xs font-normal text-muted-foreground">v{data.version}</span></h3>
            <CopyField label="MCP 地址" value={url} />
            {modes.length > 0 && <p className="text-muted-foreground">开放{modes.join('、')}模式，每个账号每天最多 {settings.daily_limit} 局。</p>}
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
            <AgentTokenForm key={editing?.id ?? 'new'} token={editing} settings={settings} busy={busy}
              full={tokens.length >= 10} save={save} cancel={() => setEditing(null)} />
          )}
        </>
      ) : <p className="text-muted-foreground">管理员暂未开放智能体接入。</p>}
      {tokens.length > 0 && (
        <section className="divide-y border-t">
          <h3 className="py-3 font-medium">我的密钥</h3>
          <p className="pb-3 text-xs text-muted-foreground">暂停或修改权限会取消该密钥的排队，不会结束已开始的对局。暂停期间有效期照常计算。</p>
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
                <div className="flex flex-wrap items-center gap-2">
                  <span className="break-all font-medium">{t.name}</span>
                  <span className="text-xs text-muted-foreground">#{t.id}</span>
                  {t.paused && <span className="rounded bg-muted px-2 py-0.5 text-xs">已暂停</span>}
                </div>
                <div className="break-all text-xs leading-5 text-muted-foreground">
                  <p>{[!t.limits.disable_pve && '人机', t.ranked && '排位', t.use_items && '可用道具', t.limits.history && '账号战绩',
                    ...automationOptions.map(({key, label}) => {
                      if (!t.limits[key]) return null;
                      if (!settings[key]) return label + '（管理员已关闭）';
                      return verificationHint(settings, key) ? label + '（当前仅查询）' : label;
                    })].filter(Boolean).join(' · ')}</p>
                  {(t.ranked || !t.limits.disable_pve) && t.limits.daily_games > 0 && <p>每天最多 {t.limits.daily_games} 局</p>}
                  {(t.ranked || !t.limits.disable_pve) && t.limits.max_carry > 0 && <p>单局带入上限 {t.limits.max_carry}</p>}
                  {t.limits.daily_spend && <p>每日预算 {Object.entries(t.limits.daily_spend).map(([code, n]) => `${currencyNames.labels.get(code)?.label ?? code} ${n}`).join('、')}</p>}
                  {(t.ranked || !t.limits.disable_pve) && <p>地图 · {venueSummary(t.limits.venues)}</p>}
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
              ) : (
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" variant="outline" disabled={busy || !!secret || !!editing || !available}
                    onClick={() => {
                      setConfirm(null);
                      setEditing(t);
                    }}>编辑权限</Button>
                  <Button size="sm" variant="outline" disabled={busy || !!editing || (t.paused && !settings.enabled)}
                    onClick={() => void togglePause(t)}>{t.paused ? '恢复' : '暂停'}</Button>
                  <Button size="sm" variant="ghost" disabled={busy || !!secret || !!editing} onClick={() => setConfirm(t.id)}>撤销</Button>
                </div>
              )}
            </div>
          ))}
        </section>
      )}
      {captcha.dialog}
    </div>
  );
}

interface AgentTokenFormProps {
  token: AgentToken | null;
  settings: AgentAccess['settings'];
  busy: boolean;
  full: boolean;
  save: (permissions: AgentPermissions, days: number) => Promise<void>;
  cancel: () => void;
}

function AgentTokenForm({token, settings, busy, full, save, cancel}: AgentTokenFormProps) {
  const [name, setName] = useState(token?.name ?? '');
  const [days, setDays] = useState('7');
  const [venues, setVenues] = useState<ScopeDraft>(token?.limits.venues ?? {mode: 'all'});
  const [budget, setBudget] = useState<(BudgetRow & {id: string})[]>(() =>
    Object.entries(token?.limits.daily_spend ?? {}).map(([currency, amount]) => ({id: nanoid(), currency, amount: String(amount)})),
  );
  const [items, setItems] = useState<string[]>(() => token?.limits.items?.map(String) ?? []);
  const [useItems, setUseItems] = useState(token?.use_items ?? false);
  const [pve, setPve] = useState(settings.pve && !!token && !token.limits.disable_pve);
  const [history, setHistory] = useState(token?.limits.history ?? false);
  const [automation, setAutomation] = useState({
    checkin: settings.checkin && !!token?.limits.checkin,
    claim_mail: settings.claim_mail && !!token?.limits.claim_mail,
    claim_missions: settings.claim_missions && !!token?.limits.claim_missions,
    buy_shop: settings.buy_shop && !!token?.limits.buy_shop,
    sell_collectibles: settings.sell_collectibles && !!token?.limits.sell_collectibles,
  });
  const [ranked, setRanked] = useState(settings.ranked && !!token?.ranked);

  const play = pve || ranked;
  const canSave = play || Object.values(automation).some(Boolean);

  const submit = (form: FormData) => {
    if (!canSave) return;
    let limits;
    try {
      const scope = play ? readScope(venues) : {mode: 'none' as const};
      if (!scope) throw new Error('请至少选择一张地图');
      limits = readLimits(form, pve, play && history, scope, budget, play && useItems ? items : []);
      if (!play && token) {
        // 隐藏的表单项不会写入 FormData，保留原有上限供以后重新授权时使用。
        limits.daily_games = token.limits.daily_games;
        limits.max_carry = token.limits.max_carry;
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : '请检查密钥限制');
      return;
    }
    void save({name: name.trim(), ranked, use_items: play && useItems, limits: {...limits, ...automation}}, Number(days));
  };

  return (
    <form className="grid min-w-0 gap-3 border-t pt-4" onSubmit={(e) => {
      e.preventDefault();
      submit(new FormData(e.currentTarget));
    }}>
      {token && (
        <div className="space-y-1">
          <h3 className="font-medium">编辑密钥 #{token.id}</h3>
          <p className="text-xs text-muted-foreground">保存后仍使用原密钥，保留原到期时间和今日已用额度。{token.paused && '编辑不会恢复已暂停的密钥。'}</p>
        </div>
      )}
      <div className="flex gap-2">
        <Input autoFocus={!!token} aria-label="密钥名称" placeholder="密钥名称，如 Codex" maxLength={48} value={name} disabled={busy} onChange={(e) => setName(e.target.value)} />
        {!token && <Select value={days} onValueChange={setDays} disabled={busy}>
          <SelectTrigger aria-label="有效期"><SelectValue /></SelectTrigger>
          <SelectContent>{['1', '7', '30', '90'].map((d) => <SelectItem key={d} value={d}>{d} 天</SelectItem>)}</SelectContent>
        </Select>}
      </div>
      <fieldset className="grid gap-3 rounded-md border p-3">
        <legend className="px-1 font-medium">签到、领奖与交易</legend>
        {automationOptions.map(({key, label, hint}) => (
          <div key={key} className="flex items-center justify-between gap-3">
            <div className="space-y-1">
              <Label htmlFor={key}>{label}</Label>
              <p className="text-xs text-muted-foreground" id={key + '-hint'}>
                {settings[key] ? hint : token?.limits[key] ? '管理员已关闭，保存时将移除此授权。' : '管理员暂未开放。'}
                {settings[key] && <span className="block font-medium text-foreground">{verificationHint(settings, key)}</span>}
              </p>
            </div>
            <Switch id={key} aria-describedby={key + '-hint'} checked={automation[key]} disabled={busy || !settings[key]}
              onCheckedChange={(checked) => setAutomation((prev) => ({...prev, [key]: checked}))} />
          </div>
        ))}
      </fieldset>
      {(settings.pve || settings.ranked) && (
        <fieldset className="grid min-w-0 gap-3 rounded-md border p-3">
          <legend className="px-1 font-medium">对局权限</legend>
          {settings.pve && (
            <div className="flex items-center justify-between">
              <Label htmlFor="allow-agent-pve">允许参加人机对局</Label>
              <Switch id="allow-agent-pve" checked={pve} disabled={busy} onCheckedChange={setPve} />
            </div>
          )}
          {settings.ranked && (
            <div className="flex items-center justify-between">
              <Label htmlFor="allow-agent-ranked">允许参加真人排位</Label>
              <Switch id="allow-agent-ranked" checked={ranked} disabled={busy} onCheckedChange={setRanked} />
            </div>
          )}
          {play ? (
            <>
              <div className="flex items-center justify-between">
                <Label htmlFor="allow-agent-items">允许消耗对局道具</Label>
                <Switch id="allow-agent-items" checked={useItems} disabled={busy} onCheckedChange={setUseItems} />
              </div>
              <div className="flex items-center justify-between">
                <Label htmlFor="allow-agent-history">允许查看手动与其他密钥的战绩</Label>
                <Switch id="allow-agent-history" checked={history} disabled={busy} onCheckedChange={setHistory} />
              </div>
              <div className="grid min-w-0 gap-2">
                <Label htmlFor="agent-venues">允许的地图</Label>
                <ResourceScopeEditor id="agent-venues" label="允许的地图" noun="地图" audience="player" source="venue"
                  value={venues} onChange={setVenues} disabled={busy} />
                <p className="text-xs text-muted-foreground">
                  {venues.mode === 'none' ? '当前禁止所有地图。要授权对局，请先调整地图范围。' : '密钥只能在管理员允许的地图范围内使用，此限制也适用于战绩查询。'}
                </p>
              </div>
            </>
          ) : (
            <p className="text-xs leading-5 text-muted-foreground">
              {token && (token.ranked || !token.limits.disable_pve) ?
                '保存后将关闭地图、道具和战绩权限，保留原有局数和带入上限。' :
                '仅签到、领奖或交易时，无需开启对局、道具和战绩权限。'}
            </p>
          )}
        </fieldset>
      )}
      <details hidden={!play && !automation.buy_shop && !budget.length} open={token || !play ? true : undefined} className="rounded-md border p-3">
        <summary className="cursor-pointer font-medium">{play ? '局数、预算与使用范围' : '每日消费预算'}</summary>
        <fieldset disabled={busy} className="mt-3 grid min-w-0 gap-3">
          <p className="text-xs text-muted-foreground">{play && '留空沿用账号和地图限制。'}金额均填货币最小单位。</p>
          <fieldset hidden={!play} disabled={!play} className="grid grid-cols-2 gap-2">
            <Label className="grid gap-2">每日局数
              <Input name="games" defaultValue={token?.limits.daily_games || undefined} type="number" min={1} max={settings.daily_limit} placeholder={`最多 ${settings.daily_limit}`} />
            </Label>
            <Label className="grid gap-2">单局带入上限
              <Input name="carry" defaultValue={token?.limits.max_carry || undefined} type="number" min={1} placeholder="不限" />
            </Label>
          </fieldset>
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
          <p className="text-xs leading-5 text-muted-foreground">商店购买和对局共用预算。不添加则不限预算。设置后只能花费列出的货币，金额为 0 表示禁止支出。开局时须够带入资金和入场费，结算后按实际支出计入开局当天。</p>
          {play && useItems && (
            <div className="grid min-w-0 gap-2">
              <Label htmlFor="agent-items">允许消耗的对局道具</Label>
              <ResourceSelect id="agent-items" multiple audience="player" source="match_item" max={256}
                placeholder="不限制道具种类" value={items} onChange={setItems} disabled={busy} />
            </div>
          )}
        </fieldset>
      </details>
      <div className="space-y-1 border-l-2 border-primary/40 pl-3 leading-6 text-muted-foreground">
        <p>智能体可查看余额和段位。授权对局后，智能体可用你的账号竞拍，按地图规则支付入场代价和成交价。</p>
        {pve && <p>人机模式与手动游玩共用收益额度。达到地图或全局上限后转为练习局，仍计入每日局数。</p>}
        {ranked && <p className="font-medium text-foreground">排位会影响你的段位分，挂机可能导致禁赛。</p>}
      </div>
      {!canSave && <p className="text-xs text-muted-foreground">请至少选择一项签到、领奖、交易或对局权限。</p>}
      <Button type="submit" disabled={busy || !name.trim() || (!token && full) || !canSave}>
        {busy ? <LoaderCircle className="animate-spin" /> : <KeyRound />}
        {token ? '保存权限' : full ? '已达到 10 个密钥上限' : '创建密钥'}
      </Button>
      {token && <Button type="button" variant="outline" disabled={busy} onClick={cancel}>取消编辑</Button>}
    </form>
  );
}
