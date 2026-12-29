'use client';

import {useEffect, useRef} from 'react';
import {useAudio} from '@/features/audio/AudioProvider';
import {useQualities} from '@/features/site';
import {effects, type EffectId} from '@/lib/audio/registry';
import {auctionFeedback, scheduleCue, type AudioFrame, type AuctionCue} from '../audio';

const clips = (Object.keys(effects) as EffectId[]).filter((id) => id.startsWith('auction.'));
const cues: Record<AuctionCue, EffectId> = {
  scan: 'auction.scan', complete: 'auction.complete', rescan: 'auction.rescan',
  item: 'auction.item', intel: 'auction.intel',
  lot: 'auction.lot', round: 'auction.round', extra: 'auction.extra',
  tick: 'auction.tick', urgent: 'auction.urgent', sold: 'auction.sold',
  unsold: 'auction.unsold', cancelled: 'auction.cancelled',
};

export function useAuctionAudio(frame: AudioFrame, snapshot: boolean, createdAt: string) {
  const audio = useAudio();
  const {qualities, qualityOf} = useQualities();
  const reveal = useRef<AbortController | null>(null);
  const delayed = useRef<AbortController | null>(null);
  const entering = useRef(true);
  const previous = useRef<AudioFrame | undefined>(undefined);
  const countdown = useRef<AbortController | null>(null);
  const session = useRef<AbortController | null>(null);
  const {view, finished} = frame;
  const active = !finished || frame.scanning;
  const {match_id: matchId, lot} = view;

  useEffect(() => {
    if (!active) return;
    // 随机生成的对局编号决定曲目，重连、换轮、换拍品都沿用同一首。
    const track = matchId.charCodeAt(0) % 2 ? 'auction.warehouse' : 'auction.night';
    void audio.playMusic(track);
    void audio.preload(clips);
    return () => {
      audio.stopMusic(450);
      audio.release(clips);
    };
  }, [audio, matchId, active]);

  useEffect(() => {
    if (!active) return;
    // 只按公开品质预载，不根据尚未揭晓的藏品请求文件。
    const urls = [...new Set(qualities.map((q) => q.reveal_url).filter(Boolean))];
    void audio.preload([], urls.slice(0, 8));
    return () => audio.release([], urls);
  }, [audio, qualities, active, matchId]);

  useEffect(() => {
    const controller = new AbortController();
    reveal.current = controller;
    return () => controller.abort();
  }, [matchId, lot, frame.viewing, frame.skipped]);

  useEffect(() => {
    const controller = new AbortController();
    delayed.current = controller;
    return () => controller.abort();
  }, [matchId, lot, view.round, view.phase, frame.viewing, finished]);

  useEffect(() => {
    const controller = new AbortController();
    session.current = controller;
    return () => {
      controller.abort();
      session.current = null;
    };
  }, [audio, matchId, lot]);

  useEffect(() => {
    const controller = new AbortController();
    countdown.current = controller;
    return () => controller.abort();
  }, [matchId, lot, view.round, view.phase, view.self.submitted, view.self.can_bid, frame.locked, frame.seconds, finished]);

  useEffect(() => {
    const reset = () => {
      previous.current = undefined;
    };
    document.addEventListener('visibilitychange', reset);
    return () => {
      reset();
      entering.current = true;
      document.removeEventListener('visibilitychange', reset);
    };
  }, []);

  useEffect(() => {
    const last = previous.current;
    const prev = snapshot && last?.view !== view ? undefined : last;
    previous.current = frame;
    const {musicScale, quality, cues: events} = auctionFeedback(prev, frame);
    const signal = session.current?.signal;
    if (active) audio.setMusicScale(musicScale);
    if (entering.current && !finished && lot === 1 && view.round === 1 && !view.self.submitted &&
        view.phase === 'bidding' && Math.abs(Date.now() - Date.parse(createdAt)) < 2500) {
      void audio.play('auction.lot', signal);
    }
    entering.current = false;
    const scanSignal = reveal.current?.signal;
    const custom = quality === undefined ? '' : qualityOf(quality).reveal_url;
    if (quality !== undefined) {
      void audio.play('auction.reveal', scanSignal, custom, quality);
    }
    for (const event of events) {
      const id = cues[event];
      if (event === 'tick' || event === 'urgent') {
        void audio.play(id, countdown.current?.signal);
      } else if (event === 'complete' && custom) {
        // 最后一件的专属音效保留完整尾音。
        continue;
      } else if (event === 'complete' || event === 'intel' || event === 'rescan') {
        const phase = delayed.current?.signal;
        if (phase) {
          scheduleCue(phase, () => {
            if (!document.hidden) void audio.play(id, phase);
          });
        }
      } else {
        void audio.play(id, event === 'scan' ? scanSignal : signal);
      }
    }
  }, [audio, createdAt, active, finished, frame, lot, qualityOf, snapshot, view]);

  // 只认本次出价请求成功，避免推送和 HTTP 回包各响一次。
  return (amount: number) => {
    const latest = previous.current;
    if (!session.current || !latest || latest.finished || latest.view.match_id !== matchId ||
      latest.view.round !== view.round || latest.view.phase !== 'bidding') return;
    countdown.current?.abort();
    void audio.play(amount ? 'auction.bid' : 'auction.pass', session.current.signal);
  };
}
