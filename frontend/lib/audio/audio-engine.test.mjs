import {existsSync} from 'node:fs';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {AudioEngine} from './audio-engine.ts';
import {effects, tracks} from './registry.ts';

const prefs = {
  audio_muted: false, master_volume: 70, music_volume: 40,
  sfx_volume: 80, ui_volume: 60, pause_on_hidden: true,
};

function fixture(t) {
  const events = {contexts: 0, loads: 0, starts: 0, stops: 0, plays: 0, closes: 0, levels: []};
  events.played = [];
  events.stopped = [];
  const element = {
    paused: true,
    play() {
      events.plays++;
      this.paused = false;
      return Promise.resolve();
    },
    pause() {
      this.paused = true;
    },
    removeAttribute() {},
    load() {},
  };
  class Context {
    state = 'running';
    constructor() {
      events.contexts++;
    }
    createGain() {
      const gain = {setValueAtTime: (n) => gain.value = n, setTargetAtTime: (n) => gain.value = n};
      events.levels.push(gain);
      return {gain, connect() {}, disconnect() {}};
    }
    createMediaElementSource() {
      return {connect() {}};
    }
    createBufferSource() {
      return {
        connect() {}, disconnect() {},
        start() {
          events.played.push(this.buffer);
          events.starts++;
        },
        stop() {
          events.stopped.push(this.buffer);
          events.stops++;
          this.onended();
        },
      };
    }
    async decodeAudioData(bytes) {
      return new TextDecoder().decode(bytes);
    }
    async close() {
      events.closes++;
    }
    async suspend() {
      this.state = 'suspended';
    }
    async resume() {
      this.state = 'running';
    }
  }
  for (const [key, value] of Object.entries({
    AudioContext: Context,
    Audio: class {
      constructor() {
        return element;
      }
    },
    fetch: async (src) => {
      events.loads++;
      return new Response(src);
    },
  })) {
    const previous = globalThis[key];
    globalThis[key] = value;
    t.after(() => {
      if (previous) globalThis[key] = previous;
      else delete globalThis[key];
    });
  }
  const engine = new AudioEngine(effects, tracks);
  engine.configure(prefs);
  return {events, element, engine};
}

test('解锁前丢弃短音效, 只恢复请求的音乐, 同曲不重启', async (t) => {
  const {engine, events, element} = fixture(t);
  assert.equal(await engine.play('preview.gavel'), false);
  await engine.playMusic('preview.loop');
  assert.equal(events.contexts, 0);
  engine.unlock();
  engine.unlock();
  await engine.playMusic('preview.loop');
  assert.equal(events.contexts, 1);
  assert.equal(events.loads, 0);
  assert.equal(events.plays, 1);
  assert.deepEqual(events.levels.slice(0, 4).map((level) => level.value), [0.7, 0.4, 0.8, 0.6]);
  engine.setHidden(true);
  assert.ok(element.paused);
  engine.setHidden(false);
  assert.equal(events.plays, 2);
  engine.configure({...prefs, audio_muted: true});
  assert.equal(events.levels[0].value, 0);
  assert.ok(element.paused);
  engine.stopMusic();
  engine.configure(prefs);
  assert.equal(events.plays, 2);
  engine.dispose();
  assert.equal(events.closes, 1);
});

test('共同资源只下载一次, 重复触发受冷却限制, 离场停止所有声音', async (t) => {
  const {engine, events} = fixture(t);
  engine.unlock();
  await engine.preload(['preview.click', 'preview.gavel']);
  await Promise.all([engine.play('preview.click'), engine.play('preview.click'), engine.play('preview.gavel')]);
  assert.equal(events.loads, 1);
  assert.equal(events.starts, 2);
  engine.stopAll();
  assert.equal(events.stops, 2);
  engine.release(['preview.click']);
  const pending = engine.play('preview.gavel');
  engine.setHidden(true);
  engine.setHidden(false);
  assert.equal(await pending, false);
  assert.equal(events.loads, 2);
  assert.equal(events.starts, 2);
});

test('静音不下载, 失败不缓存, 允许后台播放时仍限制并发', async (t) => {
  fixture(t);
  const engine = new AudioEngine({...effects, 'preview.click': {...effects['preview.click'], cooldown: 0}}, tracks);
  engine.configure({...prefs, audio_muted: true});
  engine.unlock();
  assert.equal(await engine.play('preview.click'), false);
  engine.configure({...prefs, pause_on_hidden: false});
  engine.unlock();
  engine.setHidden(true);
  const fetch = globalThis.fetch;
  globalThis.fetch = async () => new Response('', {status: 404});
  assert.equal(await engine.play('preview.click'), false);
  globalThis.fetch = fetch;
  assert.equal(await engine.play('preview.click'), true);
  assert.equal(await engine.play('preview.click'), true);
  assert.equal(await engine.play('preview.click'), false);
});

test('关闭试听只结束对应音效, 包括加载中的请求, 恢复场景音乐', async (t) => {
  const {engine, events, element} = fixture(t);
  engine.unlock();
  await engine.playMusic('preview.loop');
  const session = new AbortController();
  await engine.previewMusic('preview.loop');
  await engine.play('preview.gavel');
  await engine.play('preview.click', session.signal);
  const pending = engine.play('preview.click', session.signal);
  session.abort();
  engine.stopPreview();
  assert.equal(events.stops, 1);
  assert.equal(await pending, false);
  assert.equal(element.paused, false);
  engine.stopAll();
  assert.equal(events.stops, 2);
  assert.ok(element.paused);
});

test('淡出时重新请求同一首音乐, 旧定时器不会停止新播放', async (t) => {
  t.mock.timers.enable({apis: ['setTimeout']});
  const {engine, element} = fixture(t);
  engine.unlock();
  await engine.playMusic('preview.loop');
  engine.stopMusic(150);
  await engine.playMusic('preview.loop');
  t.mock.timers.tick(200);
  assert.equal(element.paused, false);
  engine.stopMusic(150);
  t.mock.timers.tick(200);
  assert.ok(element.paused);
});

test('压低音乐不修改玩家设置，试听结束后恢复，离场重置', async (t) => {
  const {engine, events} = fixture(t);
  engine.setMusicScale(0.35);
  engine.unlock();
  await engine.playMusic('preview.loop');
  const volume = events.levels.at(-1);
  assert.equal(volume.value, 0.35);
  await engine.previewMusic('preview.loop');
  assert.equal(volume.value, 1);
  engine.stopPreview();
  assert.equal(volume.value, 0.35);
  assert.equal(events.levels[1].value, 0.4);
  engine.stopMusic();
  await engine.playMusic('preview.loop');
  assert.equal(volume.value, 1);
});

test('变体一起预载和释放，自定义资源失败回退到默认音效', async (t) => {
  const {events} = fixture(t);
  const engine = new AudioEngine({...effects, 'preview.click': {...effects['preview.click'], variants: ['alternate.wav']}}, tracks);
  engine.configure(prefs);
  engine.unlock();
  await engine.preload(['preview.click']);
  assert.equal(events.loads, 2);
  engine.release(['preview.click']);
  await engine.preload(['preview.click']);
  assert.equal(events.loads, 4);
  globalThis.fetch = async () => new Response('', {status: 404});
  assert.equal(await engine.play('preview.click', undefined, 'missing.wav'), true);
});

test('注册的音乐、音效和变体都随前端发布', () => {
  for (const clip of Object.values({...effects, ...tracks})) {
    for (const src of [clip.src, ...clip.variants ?? []]) {
      assert.ok(existsSync(new URL('../../public' + src, import.meta.url)), src);
    }
  }
});

test('解锁、恢复音量补载，离场取消，重复解锁不重复请求', async (t) => {
  const {engine, events} = fixture(t);
  const paths = ['green.wav', 'blue.wav'];
  await engine.preload(['auction.reveal'], paths);
  engine.release([], [paths[0]]);
  assert.equal(events.loads, 0);
  engine.unlock();
  engine.unlock();
  assert.equal(events.loads, 2);
  engine.configure({...prefs, sfx_volume: 0});
  await engine.preload(['auction.lot']);
  assert.equal(events.loads, 2);
  engine.configure(prefs);
  assert.equal(events.loads, 3);
  engine.configure({...prefs, audio_muted: true});
  await engine.preload(['auction.bid']);
  engine.configure(prefs);
  assert.equal(events.loads, 5);
});

test('连续揭晓保留炫彩尾音，淡出绿色并播放新提示', async (t) => {
  assert.equal(effects['auction.reveal'].variants, undefined);
  const {engine, events} = fixture(t);
  engine.unlock();
  await engine.play('auction.reveal', undefined, 'rainbow.wav', 7);
  await engine.play('auction.reveal', undefined, 'green.wav', 2);
  assert.ok(await engine.play('auction.reveal', undefined, '', 1));
  assert.deepEqual(events.stopped, ['green.wav']);
  assert.deepEqual(events.played, ['rainbow.wav', 'green.wav', effects['auction.reveal'].src]);
  assert.ok(await engine.play('auction.reveal', undefined, 'gold.wav', 5));
  assert.equal(events.stopped.at(-1), effects['auction.reveal'].src);
});

test('后一件先加载完成，前一件不再补播', async (t) => {
  const {engine, events} = fixture(t);
  engine.unlock();
  const slow = Promise.withResolvers();
  globalThis.fetch = async (src) => src === 'slow' ? slow.promise : new Response(src);
  const first = engine.play('auction.reveal', undefined, 'slow', 6);
  assert.ok(await engine.play('auction.reveal', undefined, 'fast', 2));
  slow.resolve(new Response('slow'));
  assert.equal(await first, false);
  assert.deepEqual(events.played, ['fast']);
});

test('自定义文件超时及时使用内置提示，文件到达后只供下次使用', async (t) => {
  t.mock.timers.enable({apis: ['setTimeout']});
  const {engine, events} = fixture(t);
  engine.unlock();
  await engine.preload(['auction.reveal']);
  const slow = Promise.withResolvers();
  globalThis.fetch = async () => slow.promise;
  const pending = engine.play('auction.reveal', undefined, 'slow', 3);
  t.mock.timers.tick(80);
  assert.ok(await pending);
  slow.resolve(new Response('blue'));
  await engine.preload([], ['slow']);
  assert.deepEqual(events.played, [effects['auction.reveal'].src]);
  await engine.play('auction.reveal', undefined, 'slow', 3);
  assert.equal(events.played.at(-1), 'blue');
});
