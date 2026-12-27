'use client';

import {createContext, Suspense, useContext, useEffect, useState} from 'react';
import {usePathname} from 'next/navigation';
import {usePlayerSettings} from '@/features/player-settings/PlayerSettingsProvider';
import {requiresAdmin} from '@/lib/access';
import {AudioEngine} from '@/lib/audio/audio-engine';
import {effects, tracks} from '@/lib/audio/registry';

const Context = createContext<AudioEngine | null>(null);

export function useAudio() {
  const engine = useContext(Context);
  if (!engine) throw new Error('useAudio requires AudioProvider');
  return engine;
}

/** 只在这个叶组件读动态路径, 保留页面静态外壳。 */
function RouteAudio() {
  const path = usePathname();
  const audio = useAudio();
  useEffect(() => {
    if (requiresAdmin(path)) audio.stopAll();
  }, [audio, path]);
  return null;
}

/** 放在按账号重建的 PlayerSettingsProvider 内, 同一账号跨路由复用播放器。 */
export function AudioProvider({children}: {children: React.ReactNode}) {
  const [audio] = useState(() => new AudioEngine(effects, tracks));
  const {settings} = usePlayerSettings();

  useEffect(() => {
    if (settings) audio.configure(settings);
  }, [audio, settings]);

  useEffect(() => {
    const visibility = () => audio.setHidden(document.hidden);
    const unlock = () => audio.unlock();
    visibility();
    document.addEventListener('visibilitychange', visibility);
    document.addEventListener('click', unlock, true);
    document.addEventListener('keydown', unlock, true);
    return () => {
      document.removeEventListener('visibilitychange', visibility);
      document.removeEventListener('click', unlock, true);
      document.removeEventListener('keydown', unlock, true);
      audio.dispose();
    };
  }, [audio]);

  return (
    <Context.Provider value={audio}>
      <Suspense fallback={null}><RouteAudio /></Suspense>
      {children}
    </Context.Provider>
  );
}
