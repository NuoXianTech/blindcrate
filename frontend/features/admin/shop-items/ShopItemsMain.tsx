'use client';

import {useEffect, useMemo, useState} from 'react';
import {Plus, Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {ADMIN_PAGE_SIZE, statusToEnabled, type StatusFilter} from '@/features/admin/constants';
import {ConfirmDialog, Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {ConditionAdminService} from '@/lib/services/condition/admin';
import {ShopAdminService} from '@/lib/services/shop/admin';
import {emptyCatalog} from '@/features/admin/editors';
import type {ConditionCatalog} from '@/lib/services/condition';
import {toErrorMessage} from '@/lib/services/core';
import type {AdminShopItem} from '@/lib/services/shop';
import {ShopItemDialog, type ShopItemOptions, type ShopItemTarget} from './ShopItemDialog';
import {ShopItemRow} from './ShopItemRow';
import {ALL, STATUS_FILTERS, toRequest} from './constants';

/**
 * 商品管理: 搜索、按页签和上架状态筛选, 新建、编辑、复制、上下架、删除
 */
export function ShopItemsMain() {
  const [tab, setTab] = useState(ALL);
  const [status, setStatus] = useState<StatusFilter>('all');
  // 列表加载的时间, 用于判断销售状态
  const [loadedAt, setLoadedAt] = useState(0);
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
      async ({current: page, keyword: kw}) => {
        const res = await ShopAdminService.listShopItems({
          current: page,
          size: ADMIN_PAGE_SIZE,
          keyword: kw || undefined,
          tab: tab === ALL ? undefined : tab,
          is_enabled: statusToEnabled(status),
        });
        setLoadedAt(Date.now());
        return res;
      },
      [tab, status],
  );

  const catalog = useAdminCatalog();
  const [types, setTypes] = useState<ConditionCatalog | null>(null);

  const [editing, setEditing] = useState<ShopItemTarget | null>(null);
  const [deleting, setDeleting] = useState<AdminShopItem | null>(null);

  // 条件类型只在编辑购买条件时用到, 挂载时拉取一次
  useEffect(() => {
    if (!isAdmin) return;
    ConditionAdminService.catalog('shop.purchase')
        .then((typeData) => setTypes(typeData))
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  const tabs = data?.tabs;
  const options = useMemo<ShopItemOptions>(() => ({
    items: catalog.items,
    currencies: catalog.currencies,
    types: types ?? emptyCatalog,
    tabs: tabs ?? [],
    loaded: catalog.loaded && types !== null,
  }), [catalog.items, catalog.currencies, catalog.loaded, types, tabs]);

  // 上下架也走修改接口, 需提交全部字段
  const toggleEnabled = async (item: AdminShopItem) => {
    try {
      await ShopAdminService.updateShopItem(item.id, {...toRequest(item), is_enabled: !item.is_enabled});
      toast.success(item.is_enabled ? `已下架 ${item.name}` : `已上架 ${item.name}`);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">商品管理</h1>
        <Button onClick={() => setEditing({mode: 'new'})}>
          <Plus />
          新建商品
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
          value={tab}
          onValueChange={(value) => {
            setCurrent(1);
            setTab(value);
          }}
        >
          <SelectTrigger className="sm:w-32" aria-label="页签">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部页签</SelectItem>
            {/* 筛选中的页签可能已不在列表中, 仍保留选项 */}
            {tab !== ALL && !tabs?.includes(tab) && <SelectItem value={tab}>{tab}</SelectItem>}
            {tabs?.map((t) => (
              <SelectItem key={t} value={t}>
                {t}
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
          <SelectTrigger className="sm:w-32" aria-label="上架状态">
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
              <TableHead>商品</TableHead>
              <TableHead>页签</TableHead>
              <TableHead>内容</TableHead>
              <TableHead>价格</TableHead>
              <TableHead className="text-right">销量</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>上架时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={8} />
            ) : data?.items.length ? (
              data.items.map((item) => (
                <ShopItemRow
                  key={item.id}
                  item={item}
                  items={catalog.items}
                  currencies={catalog.currencies}
                  now={loadedAt}
                  onEdit={() => setEditing({mode: 'edit', item})}
                  onCopy={() => setEditing({mode: 'copy', item})}
                  onToggle={() => toggleEnabled(item)}
                  onDelete={() => setDeleting(item)}
                />
              ))
            ) : (
              <TableEmpty colSpan={8}>没有找到商品</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <ShopItemDialog target={editing} options={options} onClose={() => setEditing(null)} onSaved={load} />
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={`删除 ${deleting?.name ?? ''}`}
        description={`删除后商城中不再显示, 已有订单保留, 仍可退款。代码 ${deleting?.code ?? ''} 之后也不能再用。只是暂时不想卖的话, 下架即可。`}
        confirmLabel="删除"
        onConfirm={async () => {
          if (!deleting) return;
          await ShopAdminService.deleteShopItem(deleting.id);
          toast.success(`已删除 ${deleting.name}`);
          load();
        }}
      />
    </div>
  );
}
