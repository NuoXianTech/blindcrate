import type {AudioPreferences} from '@/lib/audio/audio-engine';

export interface PlayerSettings extends AudioPreferences {
  keep_one_collectible: boolean;
  version: number;
  updated_at: string | null;
}

export type SettingsPatch = Partial<Omit<PlayerSettings, 'version' | 'updated_at'>>;

export interface UpdatePlayerSettings extends SettingsPatch {
  version: number;
}

export const PLAYER_SETTINGS_CHANGED = 'player_settings:changed';
