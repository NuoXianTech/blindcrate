'use client';

import {useEffect, useEffectEvent, useRef, useState} from 'react';
import {Music2, Play, Square} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Label} from '@/components/ui/label';
import {Switch} from '@/components/ui/switch';
import {useAudio} from '@/features/audio/AudioProvider';
import type {PlayerSettings, SettingsPatch} from '@/lib/services/player-settings';

const volumes = [
  ['master_volume', '主音量'],
  ['music_volume', '背景音乐'],
  ['sfx_volume', '游戏音效'],
  ['ui_volume', '界面音效'],
] as const;
type Volume = typeof volumes[number][0];

export function AudioSettings({settings, saving, change}: {
  settings: PlayerSettings;
  saving: boolean;
  change: (patch: SettingsPatch) => Promise<void>;
}) {
  const audio = useAudio();
  const [playing, setPlaying] = useState(false);
  const [draft, setDraft] = useState<{key: Volume; value: number} | null>(null);
  const active = useRef<Volume | null>(null);
  const preview = useRef(0);
  const session = useRef<AbortController | null>(null);
  const resetDraft = useEffectEvent(() => {
    if (active.current) audio.configure(settings);
  });

  useEffect(() => {
    const controller = new AbortController();
    session.current = controller;
    return () => {
      controller.abort();
      audio.stopPreview();
      resetDraft();
    };
  }, [audio]);

  // 拖动中只调整混音, 松手、键盘操作结束或失焦时提交一次。
  const commit = (key: Volume, value: number) => {
    if (active.current !== key) return;
    active.current = null;
    setDraft(null);
    if (settings[key] !== value) void change({[key]: value});
    else audio.configure(settings);
  };

  const listen = async (key: Volume) => {
    const id = preview.current;
    const signal = session.current?.signal;
    if (key === 'music_volume') {
      if (playing) {
        preview.current++;
        audio.stopPreview(150);
        setPlaying(false);
        return;
      }
      setPlaying(true);
      const ok = await audio.previewMusic('preview.loop');
      if (signal?.aborted || id !== preview.current || ok) return;
      audio.stopPreview();
      setPlaying(false);
    } else {
      const ok = await audio.play(key === 'ui_volume' ? 'preview.click' : 'preview.gavel', signal);
      if (signal?.aborted || id !== preview.current || ok) return;
    }
    toast.error('试听未能播放，请稍后重试');
  };

  return (
    <section className="flex flex-col gap-3" aria-labelledby="audio-settings">
      <div className="flex items-center justify-between">
        <h3 id="audio-settings" className="flex items-center gap-2 text-sm font-medium text-muted-foreground">
          <Music2 className="size-4" />声音
        </h3>
        <div className="flex items-center gap-3">
          <Label htmlFor="audio-muted">静音</Label>
          <Switch id="audio-muted" checked={settings.audio_muted} disabled={saving} onCheckedChange={(next) => void change({audio_muted: next})} />
        </div>
      </div>
      {volumes.map(([key, label]) => {
        const value = draft?.key === key ? draft.value : settings[key];
        const stop = playing && key === 'music_volume';
        const action = stop ? '停止试听' : '试听' + label;
        return (
          <div key={key} className="grid grid-cols-[4rem_1fr_3rem_2rem] items-center gap-2 sm:gap-4">
            <Label htmlFor={key}>{label}</Label>
            <input
              id={key}
              type="range"
              min={0}
              max={100}
              value={value}
              aria-valuetext={value + '%'}
              className="h-8 w-full min-w-0 cursor-pointer accent-primary disabled:opacity-60"
              disabled={saving}
              onChange={(e) => {
                const value = e.currentTarget.valueAsNumber;
                active.current = key;
                setDraft({key, value});
                audio.configure({...settings, [key]: value});
              }}
              onPointerUp={(e) => commit(key, e.currentTarget.valueAsNumber)}
              onPointerCancel={(e) => commit(key, e.currentTarget.valueAsNumber)}
              onKeyUp={(e) => commit(key, e.currentTarget.valueAsNumber)}
              onBlur={(e) => commit(key, e.currentTarget.valueAsNumber)}
            />
            <span className="text-right font-mono text-sm tabular-nums">{value}%</span>
            {key !== 'master_volume' && (
              <Button
                variant="ghost" size="icon-sm" title={action} aria-label={action}
                disabled={!stop && (settings.audio_muted || !settings.master_volume || !value)}
                onClick={() => void listen(key)}
              >
                {stop ? <Square className="fill-current text-primary" /> : <Play />}
              </Button>
            )}
          </div>
        );
      })}
      <div className="flex items-center justify-between gap-4">
        <Label htmlFor="pause-on-hidden">切到后台时暂停声音</Label>
        <Switch id="pause-on-hidden" checked={settings.pause_on_hidden} disabled={saving} onCheckedChange={(next) => void change({pause_on_hidden: next})} />
      </div>
    </section>
  );
}
