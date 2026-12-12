/** 管理列表默认每页条数 */
export const ADMIN_PAGE_SIZE = 20;

/** 启用/上下架状态筛选 */
export type StatusFilter = 'all' | 'enabled' | 'disabled';

/** 已启用/已停用状态筛选项 */
export const ENABLED_STATUS_FILTERS: { value: StatusFilter; label: string }[] = [
  {value: 'all', label: '全部状态'},
  {value: 'enabled', label: '已启用'},
  {value: 'disabled', label: '已停用'},
];

/** 启用中/已停用状态筛选项 */
export const ACTIVE_STATUS_FILTERS: { value: StatusFilter; label: string }[] = [
  {value: 'all', label: '全部状态'},
  {value: 'enabled', label: '启用中'},
  {value: 'disabled', label: '已停用'},
];

/** 上架中/已下架状态筛选项 */
export const LISTING_STATUS_FILTERS: { value: StatusFilter; label: string }[] = [
  {value: 'all', label: '全部状态'},
  {value: 'enabled', label: '上架中'},
  {value: 'disabled', label: '已下架'},
];

/** 把 StatusFilter 转为后端列表接口的 is_enabled 参数 */
export function statusToEnabled(status: StatusFilter): boolean | undefined {
  return status === 'all' ? undefined : status === 'enabled';
}
