'use client';

import {conditionCount} from '@/features/admin/editors';
import {useEffect, useMemo, useState} from 'react';
import {Search, Undo2} from 'lucide-react';
import {toast} from 'sonner';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle} from '@/components/ui/dialog';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableCell, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {bundleText} from '@/features/admin/editors';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {MailboxAdminService} from '@/lib/services/mailbox/admin';
import {toErrorMessage, type CodeLabel} from '@/lib/services/core';
import type {ComposeOptions} from './ComposeDialog';
import type {AdminMail, ListAdminMailsData} from '@/lib/services/mailbox';
import {MailPreview} from './MailPreview';
import {formatDateTime} from '@/lib/utils';
import {ALL, PAGE_SIZE, mailStatus} from './constants';

/**
 * 全服邮件按发送记录展示，指定用户后显示实际投递状态
 */
export function MailList({options, sources}: {
  options: ComposeOptions;
  sources: CodeLabel[];
}) {
  const {items, currencies} = options;
  const [userInput, setUserInput] = useState('');
  const [keywordInput, setKeywordInput] = useState('');
  const [filters, setFilters] = useState<{ userID?: number; keyword: string }>({keyword: ''});
  const [source, setSource] = useState(ALL);
  const [current, setCurrent] = useState(1);
  const [detail, setDetail] = useState<AdminMail | null>(null);
  const [revoking, setRevoking] = useState<AdminMail | null>(null);
  const [revision, setRevision] = useState(0);
  const query = useMemo(() => ({
    current,
    size: PAGE_SIZE,
    user_id: filters.userID,
    source: source === ALL ? undefined : source,
    keyword: filters.keyword || undefined,
  }), [current, filters, source]);
  const [result, setResult] = useState<{
    query: typeof query;
    revision: number;
    data: ListAdminMailsData | null;
    loadedAt: number;
  } | null>(null);

  // 切换筛选的当次渲染就隐藏旧行，避免在玩家查询下操作全服邮件。
  const loading = result?.query !== query || result.revision !== revision;
  const data = loading ? null : result.data;
  const loadedAt = result?.loadedAt ?? 0;

  useEffect(() => {
    let active = true;
    MailboxAdminService.listMails(query)
        .then((data) => {
          if (active) setResult({query, revision, data, loadedAt: Date.now()});
        })
        .catch((err) => {
          if (!active) return;
          setResult({query, revision, data: null, loadedAt: 0});
          toast.error(toErrorMessage(err));
        });
    return () => {
      active = false;
    };
  }, [query, revision]);

  const handleRevoke = async () => {
    if (!revoking?.broadcast || !data?.mails.includes(revoking) || filters.userID) return;
    const {removed} = await MailboxAdminService.revokeBroadcast(revoking.id);
    toast.success(removed ? `已撤回，${removed} 封未领取的邮件已移出信箱` : '已撤回');
    setRevision((v) => v + 1);
  };

  const handleSearch = (e: React.FormEvent) => {
    e.preventDefault();
    const text = userInput.trim();
    const userID = Number(text);
    if (text && !(Number.isSafeInteger(userID) && userID > 0)) {
      toast.error('用户 ID 需为正整数');
      return;
    }
    setCurrent(1);
    setFilters({userID: text ? userID : undefined, keyword: keywordInput.trim()});
  };

  const sourceLabel = (code: string) => sources.find((s) => s.code === code)?.label ?? code;

  return (
    <div className="flex flex-col gap-4">
      <form onSubmit={handleSearch} className="flex flex-wrap gap-2">
        <Input className="w-32 font-mono" inputMode="numeric" placeholder="用户 ID" value={userInput} onChange={(e) => setUserInput(e.target.value)} />
        <Input className="w-56" placeholder="按标题搜索" value={keywordInput} onChange={(e) => setKeywordInput(e.target.value)} />
        <Button type="submit" variant="outline" size="icon" aria-label="搜索">
          <Search />
        </Button>
        <Select
          value={source}
          onValueChange={(value) => {
            setCurrent(1);
            setSource(value);
          }}
        >
          <SelectTrigger className="w-36">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部来源</SelectItem>
            {sources.map((s) => (
              <SelectItem key={s.code} value={s.code}>
                {s.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </form>

      {filters.userID && (
        <p className="text-sm text-muted-foreground">仅显示玩家 #{filters.userID} 实际收到的邮件，含已删除记录。</p>
      )}
      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>收件人</TableHead>
              <TableHead>标题</TableHead>
              <TableHead>附件</TableHead>
              <TableHead>来源</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>发送时间</TableHead>
              <TableHead>过期时间</TableHead>
              <TableHead className="w-16">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading ? (
              <TableSkeleton cols={8} />
            ) : !data ? (
              <TableEmpty colSpan={8}>
                邮件加载失败
                <Button variant="link" onClick={() => setRevision((v) => v + 1)}>重试</Button>
              </TableEmpty>
            ) : data.mails.length ? (
              data.mails.map((mail) => {
                const b = mail.broadcast;
                const attachments = bundleText(mail.attachments, items, currencies);
                const status = mailStatus(mail, loadedAt);
                let statusTitle: string | undefined;
                if (b?.revoked_at) statusTitle = `${b.revoked_username || b.revoked_by} 于 ${formatDateTime(b.revoked_at)} 撤回`;
                else if (mail.removed_at) statusTitle = `${formatDateTime(mail.removed_at)} 移出信箱`;
                else if (mail.claimed_at) statusTitle = `${formatDateTime(mail.claimed_at)} 领取`;
                return (
                  <TableRow key={`${b ? 'broadcast' : 'mail'}-${mail.id}`}>
                    <TableCell>
                      {b ? (
                        <div className="flex flex-col">
                          <span>{b.registered_before ? '发送时已注册的玩家' : '全服玩家（含新玩家）'}</span>
                          {conditionCount(b.requirements) > 0 && <span className="text-xs text-muted-foreground">{conditionCount(b.requirements)} 个收件条件</span>}
                        </div>
                      ) : (
                        <div className="flex flex-col">
                          <span>{mail.username || '-'}</span>
                          <span className="font-mono text-xs text-muted-foreground">#{mail.user_id}</span>
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="max-w-56">
                      <div className="flex min-w-0 flex-col">
                        <button
                          type="button"
                          className="cursor-pointer truncate text-left font-medium hover:underline"
                          title={mail.title}
                          onClick={() => setDetail(mail)}
                        >
                          {mail.title}
                        </button>
                        <span className="truncate text-xs text-muted-foreground">{mail.sender}</span>
                      </div>
                    </TableCell>
                    <TableCell className="max-w-48 truncate" title={attachments.join(', ') || undefined}>
                      {attachments.length ? attachments.join(', ') : <span className="text-muted-foreground">无</span>}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-col">
                        <span>{sourceLabel(mail.source)}</span>
                        <span className="max-w-32 truncate font-mono text-xs text-muted-foreground" title={mail.source_id}>
                          {mail.source_id}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant={status === '未读' || status === '已读' || status === '生效中' ? 'secondary' : 'outline'} title={statusTitle}>
                        {status}
                      </Badge>
                      {b && (
                        <p className="mt-1 text-xs text-muted-foreground tabular-nums">
                          已投递 {b.expanded}{attachments.length > 0 && ` · 已领取 ${b.claimed}`}
                        </p>
                      )}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground tabular-nums">
                      {formatDateTime(mail.created_at)}
                      {b && <p>{b.created_username || b.created_by}</p>}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground tabular-nums">{formatDateTime(mail.expires_at)}</TableCell>
                    <TableCell>
                      {!filters.userID && b && !b.revoked_at && new Date(mail.expires_at).getTime() > loadedAt && (
                        <Button variant="ghost" size="icon" title="撤回" aria-label={`撤回 ${mail.title}`} onClick={() => setRevoking(mail)}>
                          <Undo2 />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })
            ) : (
              <TableEmpty colSpan={8}>没有找到邮件</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />
      {detail && (
        <Dialog open onOpenChange={(open) => !open && setDetail(null)}>
          <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
            <DialogHeader>
              <DialogTitle>邮件详情</DialogTitle>
              <DialogDescription>{sourceLabel(detail.source)} · {mailStatus(detail, loadedAt)}</DialogDescription>
            </DialogHeader>
            <MailPreview mail={detail} options={options} />
          </DialogContent>
        </Dialog>
      )}
      <ConfirmDialog
        open={!!revoking}
        onClose={() => setRevoking(null)}
        title={`撤回全服邮件「${revoking?.title ?? ''}」？`}
        description="此操作影响所有收件人。未领取的邮件将从所有玩家的信箱移除，已领取的附件不收回。撤回后不能恢复。"
        confirmLabel="确认全服撤回"
        onConfirm={handleRevoke}
      />
    </div>
  );
}
