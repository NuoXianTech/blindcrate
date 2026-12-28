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
import type {AuditScope} from '@/lib/services/audit';
import {formatDateTime} from '@/lib/utils';
import {ALL, PAGE_SIZE, SCOPE_LABELS} from './constants';

const loadAuditActions = () => AuditAdminService.listAuditActions().then((data) => data.actions);

/**
 * 操作日志: 按来源、操作和操作人筛选
 */
export function AuditLogsMain() {
  const actionLabels = useLabels(loadAuditActions);
  const [scope, setScope] = useState<string>(ALL);
  const [action, setAction] = useState<string>(ALL);
  const [actorInput, setActorInput] = useState('');
  const [actorID, setActorID] = useState<number | undefined>();

  const {data, loading, current, setCurrent} = useAdminList(
      ({current}) => AuditAdminService.listAuditLogs({
        current,
        size: PAGE_SIZE,
        scope: scope === ALL ? undefined : (scope as AuditScope),
        action: action === ALL ? undefined : action,
        actor_id: actorID,
      }),
      [scope, action, actorID],
  );

  const handleActorSearch = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const value = actorInput.trim();
    if (value && !/^\d+$/.test(value)) {
      toast.error('操作人 ID 只能填数字');
      return;
    }
    setCurrent(1);
    setActorID(value ? Number(value) : undefined);
  };

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-2xl font-bold">操作日志</h1>

      <div className="flex flex-col gap-2 sm:flex-row">
        <form onSubmit={handleActorSearch} className="flex flex-1 gap-2">
          <Input
            inputMode="numeric"
            placeholder="操作人 ID"
            value={actorInput}
            onChange={(e) => setActorInput(e.target.value)}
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
                    {log.target_type ? `${log.target_type} #${log.target_id}` : '-'}
                  </TableCell>
                  <TableCell className="max-w-64">
                    {log.detail && Object.keys(log.detail).length > 0 ? (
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
