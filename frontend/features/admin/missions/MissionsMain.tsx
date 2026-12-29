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
import {scopeOptions} from '@/features/admin/editors';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {ConditionAdminService} from '@/lib/services/condition/admin';
import {MissionAdminService} from '@/lib/services/mission/admin';
import {VenueAdminService} from '@/lib/services/venue/admin';
import {emptyCatalog} from '@/features/admin/editors';
import type {ConditionCatalog} from '@/lib/services/condition';
import {toErrorMessage} from '@/lib/services/core';
import type {AdminMission, MissionCycle, MissionOptions} from '@/lib/services/mission';
import type {AdminVenue} from '@/lib/services/venue';
import {MissionDialog, type MissionFormOptions, type MissionTarget} from './MissionDialog';
import {MissionRow} from './MissionRow';
import {ALL, VENUE_LIMIT, toRequest} from './constants';

/**
 * 任务管理: 搜索、按周期和启用状态筛选, 新建、编辑、复制、启停、删除
 */
export function MissionsMain() {
  const [cycle, setCycle] = useState(ALL);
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
        MissionAdminService.listMissions({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          cycle: cycle === ALL ? undefined : cycle as MissionCycle,
          is_enabled: statusToEnabled(status),
        }),
      [cycle, status],
  );

  const catalog = useAdminCatalog();
  const [choices, setChoices] = useState<MissionOptions | null>(null);
  const [types, setTypes] = useState<ConditionCatalog | null>(null);
  const [venues, setVenues] = useState<AdminVenue[] | null>(null);

  const [editing, setEditing] = useState<MissionTarget | null>(null);
  const [deleting, setDeleting] = useState<AdminMission | null>(null);

  // 周期、指标、条件类型和地图在列表和编辑时都要用到, 挂载时拉取一次
  useEffect(() => {
    if (!isAdmin) return;
    Promise.all([
      MissionAdminService.listOptions(),
      ConditionAdminService.catalog('mission.claim'),
      VenueAdminService.listVenues({current: 1, size: VENUE_LIMIT}),
    ])
        .then(([optionData, typeData, venueData]) => {
          setChoices(optionData);
          setTypes(typeData);
          setVenues(venueData.venues);
        })
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  const options = useMemo<MissionFormOptions>(() => ({
    items: catalog.items,
    currencies: catalog.currencies,
    cycles: choices?.cycles ?? [],
    metrics: choices?.metrics ?? [],
    types: types ?? emptyCatalog,
    scopes: scopeOptions(venues ?? []),
    loaded: catalog.loaded && choices !== null && types !== null && venues !== null,
  }), [catalog.items, catalog.currencies, catalog.loaded, choices, types, venues]);

  // 启停也走修改接口, 需提交全部字段
  const toggleEnabled = async (mission: AdminMission) => {
    try {
      await MissionAdminService.updateMission(mission.id, {...toRequest(mission), is_enabled: !mission.is_enabled});
      toast.success(mission.is_enabled ? `已停用 ${mission.name}` : `已启用 ${mission.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">任务管理</h1>
        <Button onClick={() => setEditing({mode: 'new'})}>
          <Plus />
          新建任务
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
          value={cycle}
          onValueChange={(value) => {
            setCurrent(1);
            setCycle(value);
          }}
        >
          <SelectTrigger className="sm:w-32" aria-label="周期">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部周期</SelectItem>
            {options.cycles.map((c) => (
              <SelectItem key={c.code} value={c.code}>
                {c.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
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
              <TableHead>任务</TableHead>
              <TableHead>周期</TableHead>
              <TableHead>目标</TableHead>
              <TableHead>奖励</TableHead>
              <TableHead className="text-right">条件</TableHead>
              <TableHead className="text-right">排序</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={8} />
            ) : data?.missions.length ? (
              data.missions.map((m) => (
                <MissionRow
                  key={m.id}
                  mission={m}
                  cycleLabel={options.cycles.find((c) => c.code === m.cycle)?.label ?? m.cycle}
                  metricLabel={options.metrics.find((x) => x.key === m.metric)?.label ?? m.metric}
                  scopeLabel={options.scopes.find((s) => s.value === m.scope)?.label ?? m.scope}
                  items={catalog.items}
                  currencies={catalog.currencies}
                  onEdit={() => setEditing({mode: 'edit', mission: m})}
                  onCopy={() => setEditing({mode: 'copy', mission: m})}
                  onToggle={() => toggleEnabled(m)}
                  onDelete={() => setDeleting(m)}
                />
              ))
            ) : (
              <TableEmpty colSpan={8}>没有找到任务</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <MissionDialog target={editing} options={options} onClose={() => setEditing(null)} onSaved={load} />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后玩家看不到这个任务, 已领取的奖励不收回。代码 ${deleting?.code ?? ''} 之后也不能再用。只是暂时不想开放的话, 停用即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          await MissionAdminService.deleteMission(deleting.id);
          toast.success(`已删除 ${deleting.name}`);
          load();
        }}
      />
    </div>
  );
}
