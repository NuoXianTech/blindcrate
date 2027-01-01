'use client';

import {useState} from 'react';
import {Search} from 'lucide-react';
import {toast} from 'sonner';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableCell, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {useLabels} from '@/hooks/use-labels';
import {AuditAdminService} from '@/lib/services/audit/admin';
import type {AuditLog, AuditScope} from '@/lib/services/audit';
import {formatDateTime} from '@/lib/utils';
import {ALL, PAGE_SIZE, SCOPE_LABELS} from './constants';

const agentFields: Record<string, string> = {
  rewards_received: '领取奖励', paid: '购买实付', goods_received: '购买所得', order_status: '订单状态',
  sale_net: '出售净收入', sale_fees: '出售手续费',
  item_kinds: '藏品种类数', sold_items: '藏品 ID 与数量', sold_quantity: '出售总件数', keep_one_collectible: '收藏保护',
  checkin_day: '签到周期日', streak: '连续签到天数',
  mail_id: '邮件 ID', mails_claimed: '已领取邮件数', mails_skipped: '跳过邮件数',
  mission_code: '任务代码', claimed_count: '领取任务数',
  product_code: '商品代码', quantity: '份数', order_id: '订单编号',
  request_id: '请求编号', match_id: '对局编号', match_status: '对局状态', round: '轮次', amount: '出价（最小单位）',
  item_id: '道具 ID', venue: '地图代码', mode: '模式', practice_policy: '练习策略', error_code: '错误代码',
};

function agentFieldValue(key: string, value: unknown) {
  if (key === 'keep_one_collectible') return String(value) === 'true' ? '开启' : '关闭';
  if (key === 'order_status') {
    if (value === 'paid') return '已支付';
    if (value === 'refunded') return '已退款';
  }
  return String(value);
}

function AgentDetail({detail}: Pick<AuditLog, 'detail'>) {
  const failed = detail?.result === 'failed';
  const replayed = String(detail?.replayed) === 'true';
  const entries = Object.entries(detail ?? {}).filter(([key]) => key !== 'result' && key !== 'replayed');
  const label = failed ? '调用失败' : replayed ? '返回原订单' : '调用成功';
  const result = <Badge variant={failed ? 'destructive' : 'outline'}>{label}</Badge>;
  if (!entries.length) return result;
  return (
    <details>
      <summary className="cursor-pointer">{result} <span className="text-xs text-muted-foreground">查看详情</span></summary>
      {replayed && <p className="mt-2 text-xs text-muted-foreground">本次未重复扣款、发货或出售。</p>}
      {entries.some(([key]) => ['paid', 'goods_received', 'sale_net', 'rewards_received'].includes(key)) && (
        <p className="mt-2 text-xs text-muted-foreground">金额按货币最小单位显示，# 表示物品 ID。</p>
      )}
      <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
        {entries.map(([key, value]) => (
          <div key={key} className="contents">
            <dt className="text-muted-foreground">{agentFields[key] ?? key}</dt>
            <dd className="break-all whitespace-normal font-mono">{agentFieldValue(key, value)}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

const loadAuditActions = () => AuditAdminService.listAuditActions().then((data) => data.actions);

/**
 * 操作日志: 按来源、操作和操作人筛选
 */
export function AuditLogsMain() {
  const actionLabels = useLabels(loadAuditActions);
  const [scope, setScope] = useState<string>(ALL);
  const [action, setAction] = useState<string>(ALL);
  const [actorInput, setActorInput] = useState('');
  const [tokenInput, setTokenInput] = useState('');
  const [tokenID, setTokenID] = useState<number>();
  const [actorID, setActorID] = useState<number | undefined>();

  const {data, loading, current, setCurrent} = useAdminList(
      ({current}) => AuditAdminService.listAuditLogs({
        current,
        size: PAGE_SIZE,
        scope: scope === ALL ? undefined : (scope as AuditScope),
        action: action === ALL ? undefined : action,
        actor_id: actorID,
        target_type: tokenID ? 'agent_token' : undefined,
        target_id: tokenID,
      }),
      [scope, action, actorID, tokenID],
  );

  const handleActorSearch = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const value = actorInput.trim();
    const token = tokenInput.trim();
    if (token && (!/^[1-9]\d*$/.test(token) || !Number.isSafeInteger(Number(token)))) {
      toast.error('请输入有效的密钥 ID');
      return;
    }
    if (value && !/^\d+$/.test(value)) {
      toast.error('操作人 ID 只能填数字');
      return;
    }
    setCurrent(1);
    setTokenID(token ? Number(token) : undefined);
    setActorID(value ? Number(value) : undefined);
  };

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-2xl font-bold">操作日志</h1>

      <div className="flex flex-col gap-2 lg:flex-row">
        <form onSubmit={handleActorSearch} className="flex flex-1 gap-2">
          <Input
            inputMode="numeric"
            placeholder="操作人 ID"
            value={actorInput}
            onChange={(e) => setActorInput(e.target.value)}
            className="sm:max-w-40"
          />
          <Input
            inputMode="numeric"
            placeholder="智能体密钥 ID"
            aria-label="智能体密钥 ID"
            value={tokenInput}
            onChange={(e) => setTokenInput(e.target.value)}
            className="sm:max-w-40"
          />
          <Button type="submit" variant="secondary">
            <Search />
            筛选
          </Button>
        </form>
        <Select
          value={scope}
          onValueChange={(value) => {
            setCurrent(1);
            setScope(value);
          }}
        >
          <SelectTrigger className="sm:w-32">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部来源</SelectItem>
            <SelectItem value="user">用户</SelectItem>
            <SelectItem value="admin">管理员</SelectItem>
            <SelectItem value="agent">智能体</SelectItem>
          </SelectContent>
        </Select>
        <Select
          value={action}
          onValueChange={(value) => {
            setCurrent(1);
            setAction(value);
          }}
        >
          <SelectTrigger className="sm:w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部操作</SelectItem>
            {Object.entries(actionLabels).map(([value, label]) => (
              <SelectItem key={value} value={value}>
                {label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>时间</TableHead>
              <TableHead>操作人</TableHead>
              <TableHead>操作</TableHead>
              <TableHead>对象</TableHead>
              <TableHead>详情</TableHead>
              <TableHead>IP</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={6} />
            ) : data?.logs.length ? (
              data.logs.map((log) => (
                <TableRow key={log.id}>
                  <TableCell className="text-muted-foreground">{formatDateTime(log.created_at)}</TableCell>
                  <TableCell>
                    {log.actor_id ? (
                      <span>
                        {log.actor_username || '已删除'}
                        <span className="ml-1 text-xs text-muted-foreground">#{log.actor_id}</span>
                      </span>
                    ) : (
                      <span className="text-muted-foreground">未登录</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-2">
                      <Badge variant={log.scope === 'admin' ? 'default' : 'secondary'}>{SCOPE_LABELS[log.scope]}</Badge>
                      <span className={log.action === 'auth.login_failed' ? 'text-destructive' : undefined}>
                        {actionLabels[log.action] ?? log.action}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {log.target_type ? `${log.target_type === 'agent_token' ? '密钥' : log.target_type} #${log.target_id}` : '-'}
                  </TableCell>
                  <TableCell className="max-w-64">
                    {log.scope === 'agent' ? (
                      <AgentDetail detail={log.detail} />
                    ) : log.detail && Object.keys(log.detail).length > 0 ? (
                      <code className="block truncate font-mono text-xs text-muted-foreground" title={JSON.stringify(log.detail, null, 2)}>
                        {JSON.stringify(log.detail)}
                      </code>
                    ) : (
                      <span className="text-muted-foreground">-</span>
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground" title={log.user_agent}>
                    {log.ip || '-'}
                  </TableCell>
                </TableRow>
              ))
            ) : (
              <TableEmpty colSpan={6}>没有日志</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />
    </div>
  );
}
