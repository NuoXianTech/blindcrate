import type {Effect, EffectId, Track, TrackId} from './registry';

export interface AudioPreferences {
  audio_muted: boolean;
  master_volume: number;
  music_volume: number;
  sfx_volume: number;
  ui_volume: number;
  pause_on_hidden: boolean;
}

type Channel = 'master' | 'music' | 'sfx' | 'ui';
type Mixer = Record<Channel, GainNode>;
const MAX_VOICES = 16;
const MAX_DELAY_MS = 500;
const CUSTOM_WAIT_MS = 70;

interface Voice {
  id: EffectId;
  priority: number;
  level: GainNode;
}

function gain(ctx: AudioContext, output: AudioNode, value: number) {
  const node = ctx.createGain();
  node.gain.value = value;
  node.connect(output);
  return node;
}

/** 每个登录会话一个实例。构造期间不访问浏览器 API。 */
export class AudioEngine {
  private readonly effects: Record<EffectId, Effect>;
  private readonly tracks: Record<TrackId, Track>;
  private settings?: AudioPreferences;
  private ctx?: AudioContext;
  private mixer?: Mixer;
  private hidden = false;
  private cache = new Map<string, Promise<AudioBuffer>>();
  private voices = new Map<AudioBufferSourceNode, Voice>();
  private deferred = new Map<string, Effect['channel']>();
  private latest = new Map<EffectId, symbol>();
  private last = new Map<EffectId, number>();
  private generation = 0;
  private music?: HTMLAudioElement;
  private musicGain?: GainNode;
  private musicScale = 1;
  private scene?: TrackId;
  private preview?: TrackId;
  private current?: TrackId;
  private fadeTimer?: ReturnType<typeof setTimeout>;

  constructor(effects: Record<EffectId, Effect>, tracks: Record<TrackId, Track>) {
    this.effects = effects;
    this.tracks = tracks;
  }

  private get requested() {
    return this.preview ?? this.scene;
  }

  private volume(channel: Channel) {
    if (!this.settings || this.settings.audio_muted) return 0;
    return (this.settings[`${channel}_volume`] ?? 0) / 100;
  }

  private get paused() {
    return this.hidden && this.settings?.pause_on_hidden;
  }

  private audible(channel: Channel) {
    return !this.paused && this.volume('master') > 0 && this.volume(channel) > 0;
  }

  configure(settings: AudioPreferences) {
    this.settings = settings;
    if (this.ctx && this.mixer) {
      for (const channel of ['master', 'music', 'sfx', 'ui'] as const) {
        this.mixer[channel].gain.setTargetAtTime(this.volume(channel), this.ctx.currentTime, 0.01);
      }
    }
    this.sync();
  }

  setHidden(hidden: boolean) {
    this.hidden = hidden;
    this.sync();
  }

  /** 由用户交互同步调用。浏览器拒绝时留到下次交互重试。 */
  unlock() {
    if (!this.audible('master')) return;
    try {
      if (!this.ctx) {
        const ctx = new AudioContext();
        const master = gain(ctx, ctx.destination, this.volume('master'));
        this.mixer = {
          master,
          music: gain(ctx, master, this.volume('music')),
          sfx: gain(ctx, master, this.volume('sfx')),
          ui: gain(ctx, master, this.volume('ui')),
        };
        this.ctx = ctx;
      }
      this.sync();
    } catch {
      // 无音频设备或 API 不可用, 游戏仍可继续。
    }
  }

  private sync() {
    const ctx = this.ctx;
    if (!ctx) return;
    if (!this.audible('master')) {
      this.stopEffects();
      this.music?.pause();
      if (ctx.state === 'running') {
        // 快速切换标签页时, 用户可能在 suspend 完成前已经回来。
        void ctx.suspend().then(() => {
          if (ctx === this.ctx && this.audible('master')) this.sync();
        }).catch(() => undefined);
      }
      return;
    }
    if (ctx.state !== 'running') void ctx.resume().catch(() => undefined);
    if (this.deferred.size) void this.flushPreloads();
    if (!this.audible('music')) this.music?.pause();
    else if (this.requested && (this.current !== this.requested || this.music?.paused)) {
      void this.startMusic(this.requested);
    }
  }

  private load(ctx: AudioContext, src: string) {
    const cached = this.cache.get(src);
    if (cached) return cached;
    const pending = fetch(src).then(async (response) => {
      if (!response.ok) throw new Error('音效加载失败');
      return ctx.decodeAudioData(await response.arrayBuffer());
    }).catch((error) => {
      if (this.cache.get(src) === pending) this.cache.delete(src);
      throw error;
    });
    this.cache.set(src, pending);
    return pending;
  }

  private sources(id: EffectId) {
    const {src, variants = []} = this.effects[id];
    return [src, ...variants];
  }

  preload(ids: EffectId[], extra: string[] = []) {
    for (const id of ids) {
      for (const src of this.sources(id)) this.deferred.set(src, this.effects[id].channel);
    }
    for (const src of extra) this.deferred.set(src, 'sfx');
    return this.flushPreloads();
  }

  /** 未解锁或静音时保留需求，离场后不再补载。 */
  private async flushPreloads() {
    const ctx = this.ctx;
    if (!ctx) return;
    const jobs: Promise<AudioBuffer>[] = [];
    for (const [src, channel] of this.deferred) {
      if (!this.audible(channel)) continue;
      this.deferred.delete(src);
      jobs.push(this.load(ctx, src));
    }
    await Promise.allSettled(jobs);
  }

  release(ids: EffectId[], extra: string[] = []) {
    for (const src of [...ids.flatMap((id) => this.sources(id)), ...extra]) {
      this.deferred.delete(src);
      this.cache.delete(src);
    }
  }

  /** 自定义文件只短暂等待，超时后仍允许它进入缓存供下次使用。 */
  private async customBuffer(ctx: AudioContext, src: string, fallback: string) {
    const standard = this.load(ctx, fallback).catch(() => null);
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      const buffer = await Promise.race([
        this.load(ctx, src).catch(() => null),
        new Promise<null>((resolve) => {
          timer = setTimeout(() => resolve(null), CUSTOM_WAIT_MS);
        }),
      ]);
      return buffer ?? standard;
    } finally {
      clearTimeout(timer);
    }
  }

  /** 连续揭晓保留最重要的尾音，给新提示腾出一个位置。同级先淡出最早播放的。 */
  private reserve(ctx: AudioContext, id: EffectId, priority?: number) {
    const active = [...this.voices].filter(([, voice]) => voice.id === id);
    if (active.length < this.effects[id].maxInstances) return this.voices.size < MAX_VOICES;
    if (priority === undefined) return false;
    const [source, voice] = active.reduce((a, b) => b[1].priority < a[1].priority ? b : a);
    voice.level.gain.setTargetAtTime(0, ctx.currentTime, 0.006);
    source.stop(ctx.currentTime + 0.03);
    this.voices.delete(source);
    return true;
  }

  /** 带优先级的连续提示只允许最新请求开始播放，已播放的声音按优先级淡出。 */
  async play(id: EffectId, signal?: AbortSignal, customSrc?: string, priority?: number): Promise<boolean> {
    const {ctx, mixer, generation} = this;
    const clip = this.effects[id];
    if (!ctx || !mixer || signal?.aborted || !this.audible(clip.channel)) return false;
    const request = priority === undefined ? undefined : Symbol();
    if (request) this.latest.set(id, request);
    const start = performance.now();
    try {
      const choices = this.sources(id);
      const src = choices[Math.floor(Math.random() * choices.length)];
      const buffer = customSrc ?
        await this.customBuffer(ctx, customSrc, clip.src) :
        await this.load(ctx, src).catch((err) => {
          if (src === clip.src || signal?.aborted || generation !== this.generation) throw err;
          return this.load(ctx, clip.src);
        });
      const now = performance.now();
      if (!buffer || (request && this.latest.get(id) !== request) ||
        signal?.aborted || generation !== this.generation || ctx.state !== 'running' ||
        now - start > MAX_DELAY_MS || !this.audible(clip.channel) ||
        now - (this.last.get(id) ?? -Infinity) < clip.cooldown ||
        !this.reserve(ctx, id, priority)) return false;
      const source = ctx.createBufferSource();
      const level = gain(ctx, mixer[clip.channel], clip.volume);
      source.buffer = buffer;
      source.connect(level);
      const stop = () => source.stop();
      source.onended = () => {
        signal?.removeEventListener('abort', stop);
        this.voices.delete(source);
        source.disconnect();
        level.disconnect();
      };
      source.start();
      signal?.addEventListener('abort', stop, {once: true});
      this.last.set(id, now);
      this.voices.set(source, {id, level, priority: priority ?? 0});
      return true;
    } catch {
      return false;
    }
  }

  private stopEffects() {
    this.generation++;
    for (const source of this.voices.keys()) source.stop();
    this.voices.clear();
    this.last.clear();
  }

  /** 临时调整场景音乐，试听和玩家设置保持原音量。 */
  setMusicScale(scale: number) {
    if (this.musicScale === scale) return;
    this.musicScale = Math.max(0, Math.min(1, scale));
    if (this.ctx && this.musicGain && this.scene && this.current === this.scene && !this.preview) {
      this.musicGain.gain.setTargetAtTime(this.tracks[this.scene].volume * this.musicScale, this.ctx.currentTime, 0.06);
    }
  }

  playMusic(id: TrackId) {
    this.scene = id;
    if (this.preview) return Promise.resolve(false);
    return this.startMusic(id);
  }

  /** 试听期间保留场景意图。试听结束时只恢复最新请求。 */
  previewMusic(id: TrackId) {
    this.preview = id;
    return this.startMusic(id);
  }

  stopPreview(fadeMs = 0) {
    if (!this.preview) return;
    const scene = this.scene;
    const scale = this.musicScale;
    this.stopMusic(scene ? 0 : fadeMs);
    this.musicScale = scale;
    if (scene) void this.playMusic(scene);
  }

  private async startMusic(id: TrackId) {
    const {ctx, mixer} = this;
    if (!ctx || !mixer || !this.audible('music')) return false;
    const track = this.tracks[id];
    try {
      if (!this.music) {
        const element = new Audio();
        this.musicGain = gain(ctx, mixer.music, 0);
        ctx.createMediaElementSource(element).connect(this.musicGain);
        element.onended = () => {
          if (element === this.music && !element.loop) this.stopMusic();
        };
        this.music = element;
      }
      clearTimeout(this.fadeTimer);
      const changed = this.current !== id;
      if (changed) {
        this.music.src = track.src;
        this.music.loop = track.loop;
        this.current = id;
      }
      const scale = this.preview ? 1 : this.musicScale;
      if (changed && !this.preview) this.musicGain?.gain.setValueAtTime(0, ctx.currentTime);
      this.musicGain?.gain.setTargetAtTime(track.volume * scale, ctx.currentTime, changed && !this.preview ? 0.2 : 0.025);
      if (this.music.paused) await this.music.play();
      return this.requested === id;
    } catch {
      return false;
    }
  }

  stopMusic(fadeMs = 0) {
    this.musicScale = 1;
    this.scene = undefined;
    this.preview = undefined;
    clearTimeout(this.fadeTimer);
    const music = this.music;
    if (!music) return;
    const stop = () => {
      music.pause();
      music.removeAttribute('src');
      music.load();
      this.current = undefined;
    };
    if (fadeMs > 0 && this.ctx && this.musicGain && !music.paused) {
      this.musicGain.gain.setTargetAtTime(0, this.ctx.currentTime, fadeMs / 5000);
      this.fadeTimer = setTimeout(stop, fadeMs);
    } else stop();
  }

  stopAll() {
    this.stopEffects();
    this.stopMusic();
  }

  dispose() {
    this.stopAll();
    this.cache.clear();
    this.deferred.clear();
    this.latest.clear();
    this.music = undefined;
    this.musicGain = undefined;
    this.mixer = undefined;
    void this.ctx?.close().catch(() => undefined);
    this.ctx = undefined;
  }
}
