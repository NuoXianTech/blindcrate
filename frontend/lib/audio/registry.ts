/** 试听资源只在设置页按需加载。正式音频按场景增加独立 ID。 */
export interface Effect {
  src: string;
  variants?: readonly string[];
  channel: 'sfx' | 'ui';
  volume: number;
  cooldown: number;
  maxInstances: number;
}

export interface Track {
  src: string;
  volume: number;
  loop: boolean;
}

export const effects = {
  'preview.gavel': {src: '/audio/preview/tap.wav', channel: 'sfx', volume: 1, cooldown: 100, maxInstances: 3},
  'preview.click': {src: '/audio/preview/tap.wav', channel: 'ui', volume: 0.8, cooldown: 80, maxInstances: 2},
} satisfies Record<string, Effect>;

export const tracks = {
  'preview.loop': {src: '/audio/preview/loop.mp3', volume: 1, loop: true},
} satisfies Record<string, Track>;

export type EffectId = keyof typeof effects;
export type TrackId = keyof typeof tracks;
