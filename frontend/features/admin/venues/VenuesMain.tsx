'use client';

import {useEffect, useMemo, useState} from 'react';
import {Plus, RefreshCw, Search} from 'lucide-react';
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
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {BotAdminService} from '@/lib/services/bot/admin';
import {ConditionAdminService} from '@/lib/services/condition/admin';
import {ItemAdminService} from '@/lib/services/item/admin';
import {LootAdminService} from '@/lib/services/loot/admin';
import {VenueAdminService} from '@/lib/services/venue/admin';
import type {BotPersona} from '@/lib/services/bot';
import {emptyCatalog} from '@/features/admin/editors';
import type {ConditionCatalog} from '@/lib/services/condition';
import {toErrorMessage} from '@/lib/services/core';
import type {ItemEffect} from '@/lib/services/item';
import type {LootPoolListItem} from '@/lib/services/loot';
import type {AdminVenue} from '@/lib/services/venue';
import {RecalibrateDialog} from './RecalibrateDialog';
import {VenueDialog, type VenueOptions} from './VenueDialog';
import {VenueRow} from './VenueRow';
import {toRequest} from './constants';

/** 档位可选的掉落池和可选的人机风格的数量上限, 与列表接口的分页上限一致 */
const OPTION_LIMIT = 100;

/**
 * 地图管理: 搜索和状态筛选, 新建、编辑、启停、删除, 编辑时可以模拟货仓
 */
export function VenuesMain() {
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
        VenueAdminService.listVenues({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          is_enabled: statusToEnabled(status),
        }),
      [status],
  );

  const catalog = useAdminCatalog();
  const [pools, setPools] = useState<LootPoolListItem[] | null>(null);
  const [types, setTypes] = useState<ConditionCatalog | null>(null);
  const [effects, setEffects] = useState<ItemEffect[] | null>(null);
  const [personas, setPersonas] = useState<BotPersona[] | null>(null);

  // null: 关闭; "new": 新建; 地图: 编辑
  const [editing, setEditing] = useState<AdminVenue | 'new' | null>(null);
  const [deleting, setDeleting] = useState<AdminVenue | null>(null);
  const [recalibrating, setRecalibrating] = useState(false);

  // 掉落池、条件类型、使用效果和人机风格只在编辑时用到, 挂载时拉取一次
  useEffect(() => {
    if (!isAdmin) return;
    Promise.all([
      LootAdminService.listLootPools({current: 1, size: OPTION_LIMIT}),
      ConditionAdminService.catalog('venue.entry'),
      ItemAdminService.listItemEffects(),
      BotAdminService.listPersonas({current: 1, size: OPTION_LIMIT}),
    ])
        .then(([poolData, typeData, effectData, personaData]) => {
          setPools(poolData.pools);
          setTypes(typeData);
          setEffects(effectData.effects);
          setPersonas(personaData.personas);
        })
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  const venues = data?.venues;
  const options = useMemo<VenueOptions>(() => {
    return {
      items: catalog.items,
      currencies: catalog.currencies,
      pools: pools ?? [],
      types: types ?? emptyCatalog,
      effects: effects ?? [],
      personas: personas ?? [],
      loaded: catalog.loaded && pools !== null && types !== null && effects !== null && personas !== null,
    };
  }, [catalog.items, catalog.currencies, catalog.loaded, pools, types, effects, personas]);

  // 启停也走修改接口, 需提交全部字段, 后端会重新模拟
  const toggleEnabled = async (venue: AdminVenue) => {
    try {
      await VenueAdminService.updateVenue(venue.id, {...toRequest(venue), is_enabled: !venue.is_enabled});
      toast.success(venue.is_enabled ? `已停用 ${venue.name}` : `已启用 ${venue.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">地图管理</h1>
        <div className="flex gap-2">
          <Button variant="outline" title="修改玩法平衡设置后按新设置推导全部地图" onClick={() => setRecalibrating(true)}>
            <RefreshCw />
            重新推导
          </Button>
          <Button onClick={() => setEditing('new')}>
            <Plus />
            新建地图
          </Button>
        </div>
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
              <TableHead>地图</TableHead>
              <TableHead>模式</TableHead>
              <TableHead>入场代价</TableHead>
              <TableHead className="text-right">价值中位数</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={7} />
            ) : venues?.length ? (
              venues.map((venue) => (
                <VenueRow
                  key={venue.id}
                  venue={venue}
                  balanceUpdatedAt={data?.balance_updated_at ?? null}
                  items={catalog.items}
                  currencies={catalog.currencies}
                  onEdit={() => setEditing(venue)}
                  onToggle={() => toggleEnabled(venue)}
                  onDelete={() => setDeleting(venue)}
                />
              ))
            ) : (
              <TableEmpty colSpan={7}>没有找到地图</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <VenueDialog venue={editing} options={options} onClose={() => setEditing(null)} onSaved={load} />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后大厅中不再显示, 进行中的对局照常打完, 历史对局保留。代码 ${deleting?.code ?? ''} 之后也不能再用。只是暂时不想开放的话, 停用即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          await VenueAdminService.deleteVenue(deleting.id);
          toast.success(`已删除 ${deleting.name}`);
          load();
        }}
      />
      <RecalibrateDialog open={recalibrating} onClose={() => setRecalibrating(false)} onSaved={load} />
    </div>
  );
}
