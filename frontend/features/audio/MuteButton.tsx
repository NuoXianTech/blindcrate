'use client';

import {Volume2, VolumeX} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {usePlayerSettings} from '@/features/player-settings/PlayerSettingsProvider';
import {toErrorMessage} from '@/lib/services/core';

export function MuteButton() {
  const {settings, save, saving} = usePlayerSettings();
  if (!settings) return null;
  const muted = settings.audio_muted;
  const label = muted ? '取消静音' : '静音';
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      title={label}
      disabled={saving}
      onClick={() => void save({audio_muted: !muted}).catch((err) => toast.error(toErrorMessage(err)))}
    >
      {muted ? <VolumeX /> : <Volume2 />}
    </Button>
  );
}
