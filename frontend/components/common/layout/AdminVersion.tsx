'use client';

import {useEffect, useState} from 'react';
import {useAuth} from '@/components/common/auth';
import {apiClient, type ApiResponse} from '@/lib/services/core';

export interface VersionInfo {
  version: string;
  commit: string;
  build_time: string;
}

let backendVersionCache: VersionInfo | null = null;
let backendVersionPending: Promise<VersionInfo> | null = null;

function fetchBackendVersion(): Promise<VersionInfo> {
  if (backendVersionCache) return Promise.resolve(backendVersionCache);
  if (!backendVersionPending) {
    backendVersionPending = apiClient
        .get<ApiResponse<VersionInfo>>('/admin/version')
        .then((res) => {
          backendVersionCache = res.data.data;
          return res.data.data;
        })
        .finally(() => {
          backendVersionPending = null;
        });
  }
  return backendVersionPending;
}

function formatVersion(info: VersionInfo): string {
  const ver = /^\d/.test(info.version) ? `v${info.version}` : info.version;
  return info.commit ? `${ver} (${info.commit})` : ver;
}

/** 管理区底部的版本信息, 展示前端与后端的版本号和构建提交 */
export function AdminVersion({frontend}: {frontend: VersionInfo}) {
  const {user} = useAuth();
  const isAdmin = !!user?.is_admin;
  const [backend, setBackend] = useState<VersionInfo | null>(backendVersionCache);

  useEffect(() => {
    if (!isAdmin || backendVersionCache) return;
    let active = true;
    fetchBackendVersion()
        .then((info) => {
          if (active) setBackend(info);
        })
        .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [isAdmin]);

  return (
    <footer className="mt-auto flex flex-wrap items-center justify-end gap-x-4 gap-y-1 border-t pt-3 font-mono text-xs text-muted-foreground">
      <span title={frontend.build_time ? `构建时间: ${frontend.build_time}` : undefined}>
        前端 {formatVersion(frontend)}
      </span>
      <span title={backend?.build_time ? `构建时间: ${backend.build_time}` : undefined}>
        后端 {backend ? formatVersion(backend) : '...'}
      </span>
    </footer>
  );
}
