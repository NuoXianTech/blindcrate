'use client';

import {useEffect, useMemo, useState} from 'react';
import {Plus, Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {
  ADMIN_PAGE_SIZE,
  ENABLED_STATUS_FILTERS,
  statusToEnabled,
  type StatusFilter,
} from '@/features/admin/constants';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {CodexAdminService} from '@/lib/services/codex/admin';
import {LootAdminService} from '@/lib/services/loot/admin';
import type {AdminCodexSet} from '@/lib/services/codex';
import {toErrorMessage} from '@/lib/services/core';
import type {LootPoolListItem} from '@/lib/services/loot';
import {CodexSetDialog, type CodexSetFormOptions, type CodexSetTarget} from './CodexSetDialog';
import {CodexSetRow} from './CodexSetRow';
import {POOL_LIMIT, memberStatus, toRequest} from './constants';

/**
 * 图鉴管理: 收集组的搜索、按启用状态筛选, 新建、编辑、复制、启停、删除
 * 图鉴收录全部上架的藏品, 不需要单独配置
 */
export function CodexSetsMain() {
  const [status, setStatus] = useState<StatusFilter>('all');
  const {
    isAdmin,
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
        CodexAdminService.listSets({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          is_enabled: statusToEnabled(status),
        }),
      [status],
  );

  const catalog = useAdminCatalog();
  const [pools, setPools] = useState<LootPoolListItem[] | null>(null);

  const [editing, setEditing] = useState<CodexSetTarget | null>(null);
  const [deleting, setDeleting] = useState<AdminCodexSet | null>(null);

  // 掉落池只在编辑时用于批量添加藏品, 挂载时拉取一次
  useEffect(() => {
    if (!isAdmin) return;
    LootAdminService.listLootPools({current: 1, size: POOL_LIMIT})
        .then((poolData) => setPools(poolData.pools))
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  const options = useMemo<CodexSetFormOptions>(() => ({
    items: catalog.items,
    currencies: catalog.currencies,
    pools: pools ?? [],
    loaded: catalog.loaded && pools !== null,
  }), [catalog.items, catalog.currencies, catalog.loaded, pools]);

  // 物品目录加载完成后才能判断成员是否计入进度, 之前各行不显示不计入的数量
  const itemMap = useMemo(
      () => catalog.loaded ? new Map(catalog.items.map((i) => [i.id, i])) : null,
      [catalog.items, catalog.loaded],
  );

  // 启停也走修改接口, 需提交全部字段
  const toggleEnabled = async (set: AdminCodexSet) => {
    try {
      await CodexAdminService.updateSet(set.id, {...toRequest(set), is_enabled: !set.is_enabled});
      toast.success(set.is_enabled ? `已停用 ${set.name}` : `已启用 ${set.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <div className="flex flex-col gap-0.5">
          <h1 className="text-2xl font-bold">图鉴管理</h1>
          <p className="text-sm text-muted-foreground">图鉴收录全部上架的藏品; 这里配置收集组, 集齐后玩家可以领取奖励</p>
        </div>
        <Button onClick={() => setEditing({mode: 'new'})}>
          <Plus />
          新建收集组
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
          <SelectTrigger className="sm:w-32" aria-label="启用状态">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {ENABLED_STATUS_FILTERS.map((f) => (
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
              <TableHead>收集组</TableHead>
              <TableHead>藏品</TableHead>
              <TableHead>奖励</TableHead>
              <TableHead className="text-right">排序</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={6} />
            ) : data?.sets.length ? (
              data.sets.map((s) => (
                <CodexSetRow
                  key={s.id}
                  set={s}
                  items={catalog.items}
                  currencies={catalog.currencies}
                  excluded={itemMap && s.item_ids.filter((id) => memberStatus(itemMap.get(id)) !== 'counted').length}
                  onEdit={() => setEditing({mode: 'edit', set: s})}
                  onCopy={() => setEditing({mode: 'copy', set: s})}
                  onToggle={() => toggleEnabled(s)}
                  onDelete={() => setDeleting(s)}
                />
              ))
            ) : (
              <TableEmpty colSpan={6}>没有找到收集组</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <CodexSetDialog target={editing} options={options} onClose={() => setEditing(null)} onSaved={load} />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后玩家看不到这个收集组, 已领取的奖励不收回。代码 ${deleting?.code ?? ''} 之后也不能再用。只是暂时不想开放的话, 停用即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          await CodexAdminService.deleteSet(deleting.id);
          toast.success(`已删除 ${deleting.name}`);
          load();
        }}
      />
    </div>
  );
}
