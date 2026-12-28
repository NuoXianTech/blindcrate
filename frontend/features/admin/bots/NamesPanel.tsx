'use client';

import {useState} from 'react';
import {Pencil, Plus, Power, Search, Trash2} from 'lucide-react';
import {toast} from 'sonner';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableCell, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {BotAdminService} from '@/lib/services/bot/admin';
import type {BotName} from '@/lib/services/bot';
import {toErrorMessage} from '@/lib/services/core';
import {formatDateTime} from '@/lib/utils';
import {CreateNamesDialog} from './CreateNamesDialog';
import {NameDialog} from './NameDialog';
import {PAGE_SIZE, STATUS_FILTERS, type StatusFilter} from './constants';

/**
 * 昵称库: 搜索和状态筛选, 批量添加、修改、启停、删除
 * 开局时从启用的昵称中随机选取, 同一局不重复, 不够时用 "玩家" 加四位数字补齐
 */
export function NamesPanel() {
  const [status, setStatus] = useState<StatusFilter>('all');
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<BotName | null>(null);
  const [deleting, setDeleting] = useState<BotName | null>(null);

  const {data, loading, current, setCurrent, keywordInput, setKeywordInput, keyword, handleSearch, reload} = useAdminList(
      ({current, keyword}) => BotAdminService.listNames({
        current,
        size: PAGE_SIZE,
        keyword: keyword || undefined,
        is_enabled: status === 'all' ? undefined : status === 'enabled',
      }),
      [status],
  );

  const toggleEnabled = async (name: BotName) => {
    try {
      await BotAdminService.updateName(name.id, {name: name.name, is_enabled: !name.is_enabled});
      toast.success(name.is_enabled ? `已停用 ${name.name}` : `已启用 ${name.name}`);
      await reload();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  const handleDelete = async () => {
    if (!deleting) return;
    await BotAdminService.deleteName(deleting.id);
    toast.success(`已删除 ${deleting.name}`);
    await reload();
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <form onSubmit={handleSearch} className="flex flex-1 gap-2">
          <Input
            placeholder="按昵称搜索"
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            className="sm:max-w-xs"
          />
          <Button type="submit" variant="secondary">
            <Search />
            搜索
          </Button>
        </form>
        <Select
          value={status}
          onValueChange={(value) => {
            setCurrent(1);
            setStatus(value as StatusFilter);
          }}
        >
          <SelectTrigger className="sm:w-32" aria-label="启用状态">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {STATUS_FILTERS.map((f) => (
              <SelectItem key={f.value} value={f.value}>
                {f.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button onClick={() => setCreating(true)}>
          <Plus />
          添加昵称
        </Button>
      </div>

      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>昵称</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={4} />
            ) : data?.names.length ? (
              data.names.map((n) => (
                <TableRow key={n.id}>
                  <TableCell className="font-medium">{n.name}</TableCell>
                  <TableCell>
                    <Badge variant={n.is_enabled ? 'secondary' : 'outline'}>{n.is_enabled ? '已启用' : '已停用'}</Badge>
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground tabular-nums">{formatDateTime(n.updated_at)}</TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-1">
                      <Button variant="ghost" size="icon" title="编辑" aria-label="编辑" onClick={() => setEditing(n)}>
                        <Pencil />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        title={n.is_enabled ? '停用' : '启用'}
                        aria-label={n.is_enabled ? '停用' : '启用'}
                        className={n.is_enabled ? undefined : 'text-destructive'}
                        onClick={() => toggleEnabled(n)}
                      >
                        <Power />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        title="删除"
                        aria-label="删除"
                        className="hover:text-destructive"
                        onClick={() => setDeleting(n)}
                      >
                        <Trash2 />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))
            ) : (
              <TableEmpty colSpan={4}>
                {keyword || status !== 'all' ? '没有找到昵称' : '还没有昵称, 人机暂时用“玩家”加四位数字; 添加昵称或在导入导出中导入配置包'}
              </TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <CreateNamesDialog open={creating} onClose={() => setCreating(false)} onSaved={reload} />
      <NameDialog name={editing} onClose={() => setEditing(null)} onSaved={reload} />

      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description="删除后开局时不再选取, 已开局的对局中保存的是昵称本身, 不受影响。只是暂时不想用的话, 停用即可。"
        confirmLabel="删除"
        onConfirm={handleDelete}
      />
    </div>
  );
}
