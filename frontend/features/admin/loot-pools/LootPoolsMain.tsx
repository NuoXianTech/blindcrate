'use client';

import {useState} from 'react';
import {Plus, Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {
  ACTIVE_STATUS_FILTERS,
  ADMIN_PAGE_SIZE,
  statusToEnabled,
  type StatusFilter,
} from '@/features/admin/constants';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {LootAdminService} from '@/lib/services/loot/admin';
import {toErrorMessage} from '@/lib/services/core';
import type {LootPoolListItem} from '@/lib/services/loot';
import {EntriesDialog} from './EntriesDialog';
import {LootPoolDialog} from './LootPoolDialog';
import {LootPoolRow} from './LootPoolRow';
import {toRequest} from './constants';

/**
 * 掉落池管理: 搜索和状态筛选, 新建、编辑、启停、删除, 编辑条目
 */
export function LootPoolsMain() {
  const [status, setStatus] = useState<StatusFilter>('all');
  const {
    data,
    loading,
    current,
    setCurrent,
    keywordInput,
    setKeywordInput,
    handleSearch,
    reload: load,
  } = useAdminList(
      ({current: page, keyword: kw}) =>
        LootAdminService.listLootPools({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          is_enabled: statusToEnabled(status),
        }),
      [status],
  );

  // null: 关闭; "new": 新建; 掉落池: 编辑
  const [editing, setEditing] = useState<LootPoolListItem | 'new' | null>(null);
  const [entriesOf, setEntriesOf] = useState<LootPoolListItem | null>(null);
  const [deleting, setDeleting] = useState<LootPoolListItem | null>(null);

  // 启停也走修改接口, 需提交全部字段
  const toggleEnabled = async (pool: LootPoolListItem) => {
    try {
      await LootAdminService.updateLootPool(pool.id, {...toRequest(pool), is_enabled: !pool.is_enabled});
      toast.success(pool.is_enabled ? `已停用 ${pool.name}` : `已启用 ${pool.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">掉落池</h1>
        <Button onClick={() => setEditing('new')}>
          <Plus />
          新建掉落池
        </Button>
      </div>

      <div className="flex flex-col gap-2 sm:flex-row">
        <form onSubmit={handleSearch} className="flex flex-1 gap-2">
          <Input
            placeholder="代码或名称"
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
          <SelectTrigger className="sm:w-32">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {ACTIVE_STATUS_FILTERS.map((f) => (
              <SelectItem key={f.value} value={f.value}>
                {f.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>掉落池</TableHead>
              <TableHead className="text-right">条目数</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={5} />
            ) : data?.pools.length ? (
              data.pools.map((pool) => (
                <LootPoolRow
                  key={pool.id}
                  pool={pool}
                  onEntries={() => setEntriesOf(pool)}
                  onEdit={() => setEditing(pool)}
                  onToggle={() => toggleEnabled(pool)}
                  onDelete={() => setDeleting(pool)}
                />
              ))
            ) : (
              <TableEmpty colSpan={5}>没有找到掉落池</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <LootPoolDialog pool={editing} onClose={() => setEditing(null)} onSaved={load} />
      <EntriesDialog pool={entriesOf} onClose={() => setEntriesOf(null)} onSaved={load} />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后无法恢复, ${
          deleting && deleting.entry_count > 0 ? `${deleting.entry_count} 个条目会一同删除。` : '当前没有条目。'
        }引用了代码 ${deleting?.code ?? ''} 的地图将无法生成货仓, 需要先修改地图的档位。只是暂时不想用的话, 停用即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          const {entry_count: entries} = await LootAdminService.deleteLootPool(deleting.id);
          toast.success(entries > 0 ? `已删除 ${deleting.name} 和 ${entries} 个条目` : `已删除 ${deleting.name}`);
          load();
        }}
      />
    </div>
  );
}
