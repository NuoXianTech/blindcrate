import {useEffect, useState} from 'react';
import {Copy, KeyRound, LoaderCircle} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Switch} from '@/components/ui/switch';
import {useCaptchaDialog} from '@/features/captcha';
import {CancelledError} from '@/hooks/use-submit';
import {AgentService, type AgentAccess} from '@/lib/services/agent';
import {toErrorMessage} from '@/lib/services/core';
import {formatDateTime} from '@/lib/utils';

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
  const [useItems, setUseItems] = useState(false);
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

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p role="status" className="text-sm text-muted-foreground">正在读取密钥…</p>;

  const {tokens, settings} = data;
  const modes = [settings.pve && '人机', settings.ranked && '排位'].filter(Boolean);
  const create = async () => {
    setBusy(true);
    try {
      const challenge = await captcha.verify(ranked ? 'ranked' : 'match');
      const result = await AgentService.create(name.trim(), Number(days), ranked, useItems, challenge);
      setSecret(result.key);
      setData({settings, tokens: [result.token, ...tokens]});
      setName('');
      setRanked(false);
      setUseItems(false);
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
      setData({settings, tokens: tokens.filter((t) => t.id !== id)});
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
            <h3 className="font-medium">MCP 地址</h3>
            <CopyField label="MCP 地址" value={`${window.location.origin}/api/v1/mcp`} />
            <p className="text-muted-foreground">开放{modes.join('、')}模式，每个账号每天最多 {settings.daily_limit} 局。</p>
            {settings.venues && <p className="break-all text-muted-foreground">允许的地图为 {settings.venues}</p>}
          </div>
          {secret ? (
            <div className="grid min-w-0 gap-2 border-l-2 border-primary pl-3" role="status">
              <h3 className="font-medium">密钥只显示这一次</h3>
              <p className="text-muted-foreground">复制到客户端的 Bearer 令牌配置中，切换标签或关闭窗口后无法再查看。</p>
              <CopyField label="密钥" value={secret} />
              <Button variant="outline" onClick={() => setSecret('')}>已保存，隐藏密钥</Button>
            </div>
          ) : (
            <form className="grid gap-3 border-t pt-4" onSubmit={(e) => {
              e.preventDefault();
              void create();
            }}>
              <div className="flex gap-2">
                <Input aria-label="密钥名称" placeholder="密钥名称，如 Codex" maxLength={48} value={name} disabled={busy} onChange={(e) => setName(e.target.value)} />
                <Select value={days} onValueChange={setDays} disabled={busy}>
                  <SelectTrigger aria-label="有效期"><SelectValue /></SelectTrigger>
                  <SelectContent>{['1', '7', '30', '90'].map((d) => <SelectItem key={d} value={d}>{d} 天</SelectItem>)}</SelectContent>
                </Select>
              </div>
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
              <div className="space-y-1 border-l-2 border-primary/40 pl-3 leading-6 text-muted-foreground">
                <p>智能体可用你的账号竞拍，按地图规则支付入场代价和成交价，拍得的藏品进入你的背包。智能体可查看余额和段位。</p>
                <p>人机模式与手动游玩共用收益额度。达到地图或全局上限后转为练习局，仍计入每日局数。</p>
                {ranked && <p className="font-medium text-foreground">排位会影响你的段位分，挂机可能导致禁赛。</p>}
              </div>
              <Button type="submit" disabled={busy || !name.trim() || tokens.length >= 10 || (!settings.pve && !ranked)}>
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
          {tokens.map((t) => (
            <div key={t.id} className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 space-y-1">
                <p className="break-all font-medium">{t.name}{t.ranked && ' · 已授权排位'}{t.use_items && ' · 可消耗道具'}</p>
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
