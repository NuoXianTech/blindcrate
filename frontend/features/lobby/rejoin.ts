import type {MatchView} from '@/lib/services/match';

/** 选择过暂不回去的对局 ID, 存在 sessionStorage, 同一个标签页内不再弹出对话框 */
const DISMISSED_KEY = 'match:rejoin-dismissed';

/** 这局是否已经选择过暂不回去 */
export function isDismissed(id: string) {
  try {
    return sessionStorage.getItem(DISMISSED_KEY) === id;
  } catch {
    return false;
  }
}

export function rememberDismissal(id: string) {
  try {
    sessionStorage.setItem(DISMISSED_KEY, id);
  } catch {
    // 不能写 sessionStorage 时下次进入再问一次
  }
}

/** 重连查询决定当前对局，同局有较新的推送时保留推送。 */
export function currentAfterRefresh<T extends Pick<MatchView, 'id' | 'version'>>(prev: T | null, current: T | null) {
  return current && prev?.id === current.id && prev.version > current.version ? prev : current;
}
