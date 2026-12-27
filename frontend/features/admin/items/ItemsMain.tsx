'use client';

import {useEffect, useState} from 'react';
import {Plus, Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {
  ADMIN_PAGE_SIZE,
  LISTING_STATUS_FILTERS,
  statusToEnabled,
  type StatusFilter,
} from '@/features/admin/constants';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useQualities} from '@/features/site';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {ItemAdminService} from '@/lib/services/item/admin';
import {WalletAdminService} from '@/lib/services/wallet/admin';
import {toErrorMessage} from '@/lib/services/core';
import type {AdminItem, ItemCategory, ItemEffect} from '@/lib/services/item';
import type {Currency} from '@/lib/services/wallet';
import {ItemDialog} from './ItemDialog';
import {ItemRow} from './ItemRow';
import {toRequest} from './constants';

/**
 * 物品管理: 搜索、品质、类别和状态筛选, 新建、编辑、上下架、删除
 */
export function ItemsMain() {
  const {qualities, refresh: refreshQualities} = useQualities();
  const [quality, setQuality] = useState('all');
  const [category, setCategory] = useState('all');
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
        ItemAdminService.listItems({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          quality: quality === 'all' ? undefined : Number(quality),
          category: category === 'all' ? undefined : category,
          is_enabled: statusToEnabled(status),
        }),
      [quality, category, status],
  );
  const [currencies, setCurrencies] = useState<Currency[]>([]);
  const [categories, setCategories] = useState<ItemCategory[]>([]);
  const [effects, setEffects] = useState<ItemEffect[]>([]);
  // 效果参数里的奖励(如礼包的内容)从物品目录中选择
  const catalog = useAdminCatalog();

  // null: 关闭; "new": 新建; 物品: 编辑
  const [editing, setEditing] = useState<AdminItem | 'new' | null>(null);
  const [deleting, setDeleting] = useState<AdminItem | null>(null);

  useEffect(() => {
    if (!isAdmin) return;
    void refreshQualities().catch((err) => toast.error(toErrorMessage(err)));
    Promise.all([
      WalletAdminService.listCurrencies(),
      ItemAdminService.listItemCategories(),
      ItemAdminService.listItemEffects(),
    ])
        .then(([currencyData, categoryData, effectData]) => {
          setCurrencies(currencyData.currencies);
          setCategories(categoryData.categories);
          setEffects(effectData.effects);
        })
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin, refreshQualities]);

  // 上下架也走修改接口, 需提交全部字段
  const toggleEnabled = async (item: AdminItem) => {
    try {
      await ItemAdminService.updateItem(item.id, {...toRequest(item), is_enabled: !item.is_enabled});
      toast.success(item.is_enabled ? `已下架 ${item.name}` : `已上架 ${item.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">物品管理</h1>
        <Button onClick={() => setEditing('new')}>
          <Plus />
          新建物品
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
          value={quality}
          onValueChange={(value) => {
            setCurrent(1);
            setQuality(value);
          }}
        >
          <SelectTrigger className="sm:w-32">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部品质</SelectItem>
            {qualities.map((q) => (
              <SelectItem key={q.level} value={String(q.level)}>
                <span className={q.text}>{q.name}</span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={category}
          onValueChange={(value) => {
            setCurrent(1);
            setCategory(value);
          }}
        >
          <SelectTrigger className="sm:w-32">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部类别</SelectItem>
            {categories.map((c) => (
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
          <SelectTrigger className="sm:w-32">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {LISTING_STATUS_FILTERS.map((f) => (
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
              <TableHead>物品</TableHead>
              <TableHead>品质</TableHead>
              <TableHead>类别</TableHead>
              <TableHead className="text-right">回收价</TableHead>
              <TableHead>尺寸</TableHead>
              <TableHead className="text-right">持有人数</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={9} />
            ) : data?.items.length ? (
              data.items.map((item) => (
                <ItemRow
                  key={item.id}
                  item={item}
                  currency={currencies.find((c) => c.code === item.sell_currency)}
                  category={categories.find((c) => c.code === item.category)}
                  effect={effects.find((e) => e.code === item.effect)}
                  onEdit={() => setEditing(item)}
                  onToggle={() => toggleEnabled(item)}
                  onDelete={() => setDeleting(item)}
                />
              ))
            ) : (
              <TableEmpty colSpan={9}>没有找到物品</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <ItemDialog
        item={editing}
        currencies={currencies}
        categories={categories}
        effects={effects}
        items={catalog.items}
        onClose={() => setEditing(null)}
        onSaved={load}
      />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后无法恢复, 物品 ID 不会被复用。${
          deleting && deleting.holder_count > 0 ?
            ` 当前有 ${deleting.holder_count} 名玩家持有, 他们背包中的物品会保留并显示为「未知物品 #${deleting.id}」。` :
            ' 当前没有玩家持有。'
        }只是不想再掉落或发放的话, 下架即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          const {holder_count: holders} = await ItemAdminService.deleteItem(deleting.id);
          toast.success(holders > 0 ? `已删除 ${deleting.name}, ${holders} 名玩家的背包中保留为未知物品` : `已删除 ${deleting.name}`);
          load();
        }}
      />
    </div>
  );
}
