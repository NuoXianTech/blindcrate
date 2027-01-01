import {useEffect, useMemo, useState} from 'react';
import {OptionsService, type ResourceOption, type ResourcePage, type ResourceQuery} from '@/lib/services/options';

export type ResourceSource =
  | {options: readonly ResourceOption[]; audience?: never; source?: never}
  | {audience: 'admin'; source: string; options?: never}
  | {audience: 'player'; source: 'venue' | 'history_venue' | 'currency' | 'match_item'; options?: never};

export type ResourceLoader = (query: ResourceQuery, signal: AbortSignal) => Promise<ResourcePage>;

export function useResourceLoader({audience, source}: ResourceSource) {
  return useMemo<ResourceLoader | undefined>(() => {
    if (audience === 'admin') return (query, signal) => OptionsService.admin(source, query, signal);
    if (audience === 'player') return (query, signal) => OptionsService.player(source, query, signal);
  }, [audience, source]);
}

// 只查询当前还缺少的名称。已删除或不可见的值保留原编码，交给用户决定是否移除。
export function useSelection(load: ResourceLoader | undefined, options: readonly ResourceOption[] | undefined, values: string[]) {
  const [resolved, setResolved] = useState(new Map<string, ResourceOption | null>());
  const [failure, setFailure] = useState('');
  const labels = options ? new Map(options.map((item) => [item.value, item])) : resolved;
  const missing = load ? [...new Set(values)].filter((value) => !labels.has(value)).slice(0, 256) : [];
  const key = missing.length ? JSON.stringify(missing) : '';

  useEffect(() => {
    if (!load || !key || failure === key) return;
    const controller = new AbortController();
    const batch: [string, ...string[]] = JSON.parse(key);
    load({values: batch}, controller.signal).then(({items}) => {
      if (controller.signal.aborted) return;
      setResolved((previous) => {
        const next = new Map(previous);
        for (const value of batch) next.set(value, null);
        for (const item of items) next.set(item.value, item);
        return next;
      });
    }).catch(() => {
      if (!controller.signal.aborted) setFailure(key);
    });
    return () => controller.abort();
  }, [load, key, failure]);

  function remember(item: ResourceOption) {
    if (load) setResolved((previous) => new Map(previous).set(item.value, item));
  }

  return {labels, remember, failed: Boolean(key && key === failure), retry: () => setFailure('')};
}

// 由搜索词作为组件 key。搜索变更或弹层关闭时，取消计时器及在途请求。
export function useResourcePages(load: ResourceLoader, search: string) {
  const [page, setPage] = useState<ResourcePage>({items: []});
  const [cursor, setCursor] = useState<string>();
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  useEffect(() => {
    if (status !== 'loading') return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      load({search, cursor}, controller.signal).then((result) => {
        if (controller.signal.aborted) return;
        setPage((previous) => {
          if (!cursor) return result;
          const items = new Map(previous.items.map((item) => [item.value, item]));
          for (const item of result.items) items.set(item.value, item);
          return {...result, items: [...items.values()]};
        });
        setStatus('ready');
      }).catch(() => {
        if (!controller.signal.aborted) setStatus('error');
      });
    }, search && !cursor ? 250 : 0);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [load, search, cursor, status]);

  function next() {
    // 游标可能因资源变动而失效，重试时从首页恢复。
    if (status === 'error') setPage({items: []});
    setCursor(status === 'error' ? undefined : page.next_cursor);
    setStatus('loading');
  }

  return {page, status, next};
}

export function useAdminLabels(source: string, values: string[]) {
  const load = useResourceLoader({audience: 'admin', source});
  const {labels} = useSelection(load, undefined, values);
  return (value: string) => labels.get(value)?.label ?? value;
}
