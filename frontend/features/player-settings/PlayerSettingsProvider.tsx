'use client';

import {createContext, useCallback, useContext, useEffect, useMemo, useRef, useState} from 'react';
import {useAuth} from '@/features/auth';
import {useWsConnected, useWsEvent} from '@/hooks/use-ws';
import {ApiError, toErrorMessage} from '@/lib/services/core';
import {PlayerSettingsService, PLAYER_SETTINGS_CHANGED, type PlayerSettings, type SettingsPatch} from '@/lib/services/player-settings';

interface Value {
  settings: PlayerSettings | null;
  error: string;
  saving: boolean;
  refresh: () => Promise<PlayerSettings>;
  save: (patch: SettingsPatch) => Promise<void>;
  /** 游戏设置弹窗是否打开, 弹窗见 GameSettingsDialog */
  dialogOpen: boolean;
  openDialog: () => void;
  closeDialog: () => void;
}

const Context = createContext<Value | null>(null);

/** 每个账号使用独立状态, 切换账号时丢弃请求和偏好。 */
export function PlayerSettingsProvider({children}: {children: React.ReactNode}) {
  const {user} = useAuth();
  return <Session key={user?.id ?? 0} userID={user?.id}>{children}</Session>;
}

function Session({userID, children}: {userID?: number; children: React.ReactNode}) {
  const [settings, setSettings] = useState<PlayerSettings | null>(null);
  const [error, setError] = useState('');
  const [pending, setPending] = useState<SettingsPatch | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const latest = useRef<PlayerSettings | null>(null);
  const alive = useRef(true);
  const savingRef = useRef(false);
  const readID = useRef(0);
  const connected = useWsConnected();

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const accept = useCallback((next: PlayerSettings) => {
    if (alive.current && (!latest.current || next.version >= latest.current.version)) {
      latest.current = next;
      setSettings(next);
      setError('');
    }
  }, []);

  const refresh = useCallback(async () => {
    if (!userID) throw new ApiError('请先登录');
    const id = ++readID.current;
    const startedVersion = latest.current?.version;
    try {
      const next = await PlayerSettingsService.read();
      if (!alive.current) throw new ApiError('账号已切换, 请重新操作');
      accept(next);
      return latest.current ?? next;
    } catch (err) {
      // 旧请求失败不能覆盖后续请求或推送已经读到的设置。
      if (alive.current && id === readID.current && latest.current?.version === startedVersion) setError(toErrorMessage(err));
      throw err;
    }
  }, [userID, accept]);

  const save = useCallback(async (patch: SettingsPatch) => {
    if (savingRef.current || !latest.current || !userID) throw new Error('游戏设置暂时无法保存');
    savingRef.current = true;
    setPending(patch);
    try {
      const next = await PlayerSettingsService.update({...patch, version: latest.current.version});
      if (!alive.current) throw new ApiError('账号已切换, 请重新操作');
      accept(next);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && alive.current) await refresh().catch(() => undefined);
      throw err;
    } finally {
      savingRef.current = false;
      if (alive.current) setPending(null);
    }
  }, [userID, accept, refresh]);

  useEffect(() => {
    if (userID) void refresh().catch(() => undefined);
  }, [userID, connected, refresh]);

  useWsEvent<PlayerSettings>(PLAYER_SETTINGS_CHANGED, (next) => {
    if (userID) accept(next);
  });

  useEffect(() => {
    const visible = () => {
      if (userID && document.visibilityState === 'visible') void refresh().catch(() => undefined);
    };
    document.addEventListener('visibilitychange', visible);
    return () => document.removeEventListener('visibilitychange', visible);
  }, [userID, refresh]);

  const openDialog = useCallback(() => setDialogOpen(true), []);
  const closeDialog = useCallback(() => setDialogOpen(false), []);

  const value = useMemo(
      () => ({
        settings: settings && pending ? {...settings, ...pending} : settings,
        error, saving: !!pending, refresh, save, dialogOpen, openDialog, closeDialog,
      }),
      [settings, error, pending, refresh, save, dialogOpen, openDialog, closeDialog],
  );
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function usePlayerSettings() {
  const value = useContext(Context);
  if (!value) throw new Error('usePlayerSettings requires PlayerSettingsProvider');
  return value;
}
