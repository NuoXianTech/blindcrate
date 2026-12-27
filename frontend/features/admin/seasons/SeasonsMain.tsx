'use client';

import {useEffect, useMemo, useState} from 'react';
import {Plus, Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {ADMIN_PAGE_SIZE} from '@/features/admin/constants';
import {Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {RankedAdminService} from '@/lib/services/ranked/admin';
import {SeasonAdminService} from '@/lib/services/season/admin';
import {toErrorMessage} from '@/lib/services/core';
import type {Tier} from '@/lib/services/ranked';
import type {Season} from '@/lib/services/season';
import {SeasonActionDialog, type SeasonAction} from './SeasonActionDialog';
import {SeasonDialog, type SeasonOptions} from './SeasonDialog';
import {SeasonRow} from './SeasonRow';
import {STATUS_FILTERS, type StatusFilter} from './constants';

/**
 * 赛季管理: 搜索和状态筛选, 新建、编辑、提前结束、删除
 */
export function SeasonsMain() {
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
        SeasonAdminService.listSeasons({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          status: status === 'all' ? undefined : status,
        }),
      [status],
  );

  const catalog = useAdminCatalog();
  const [tiers, setTiers] = useState<Tier[] | null>(null);

  // null: 关闭; "new": 新建; 赛季: 编辑
  const [editing, setEditing] = useState<Season | 'new' | null>(null);
  const [acting, setActing] = useState<{ season: Season; action: SeasonAction } | null>(null);

  // 段位只在编辑奖励时用到, 挂载时拉取一次
  useEffect(() => {
    if (!isAdmin) return;
    RankedAdminService.listTiers()
        .then((data) => setTiers(data.tiers))
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  const options = useMemo<SeasonOptions>(() => ({
    items: catalog.items,
    currencies: catalog.currencies,
    tiers: tiers ?? [],
    loaded: catalog.loaded && tiers !== null,
  }), [catalog.items, catalog.currencies, catalog.loaded, tiers]);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">赛季管理</h1>
        <Button onClick={() => setEditing('new')}>
          <Plus />
          新建赛季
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
            {STATUS_FILTERS.map((f) => (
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
              <TableHead>赛季</TableHead>
              <TableHead>开始时间</TableHead>
              <TableHead>结束时间</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={6} />
            ) : data?.seasons.length ? (
              data.seasons.map((season) => (
                <SeasonRow
                  key={season.id}
                  season={season}
                  onEdit={() => setEditing(season)}
                  onEnd={() => setActing({season, action: 'end'})}
                  onDelete={() => setActing({season, action: 'delete'})}
                />
              ))
            ) : (
              <TableEmpty colSpan={6}>没有找到赛季</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <SeasonDialog season={editing} options={options} onClose={() => setEditing(null)} onSaved={load} />
      <SeasonActionDialog target={acting} onClose={() => setActing(null)} onSaved={load} />
    </div>
  );
}
