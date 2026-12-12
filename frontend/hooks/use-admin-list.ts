'use client';

import {useCallback, useEffect, useRef, useState} from 'react';
import {toast} from 'sonner';
import {useAuth} from '@/components/common/auth';
import {toErrorMessage} from '@/lib/services/core';

/**
 * 管理后台分页/搜索列表的通用状态:
 * 确认是管理员后自动拉取, 筛选条件变化时重新拉取, 请求失败时弹出错误提示
 */
export function useAdminList<T>(
    fetcher: (params: { current: number; keyword: string }) => Promise<T>,
    deps: readonly unknown[] = [],
    initialKeyword = '',
) {
  const {user: me} = useAuth();
  const isAdmin = !!me?.is_admin;
  const [keywordInput, setKeywordInput] = useState(initialKeyword);
  const [keyword, setKeyword] = useState(initialKeyword.trim());
  const [current, setCurrent] = useState(1);
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(true);

  const fetcherRef = useRef(fetcher);
  useEffect(() => {
    fetcherRef.current = fetcher;
  });

  const depsKey = JSON.stringify(deps);

  const reload = useCallback(async () => {
    // 确认是管理员后再拉取, 否则 AdminGuard 会跳走
    if (!isAdmin) return;
    setLoading(true);
    try {
      setData(await fetcherRef.current({current, keyword}));
    } catch (err) {
      toast.error(toErrorMessage(err));
    } finally {
      setLoading(false);
    }
    // depsKey 仅用于触发重新拉取
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current, keyword, isAdmin, depsKey]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 筛选条件变化时重新拉取
    void reload();
  }, [reload]);

  const handleSearch = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setCurrent(1);
    setKeyword(keywordInput.trim());
  };

  return {
    user: me,
    isAdmin,
    data,
    loading,
    current,
    setCurrent,
    keywordInput,
    setKeywordInput,
    keyword,
    handleSearch,
    reload,
  };
}
