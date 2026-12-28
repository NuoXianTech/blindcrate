'use client';

import {useEffect, useRef} from 'react';
import {useAudio} from '@/features/audio/AudioProvider';
import {effects, type EffectId} from '@/lib/audio/registry';
import {auctionFeedback, type AudioFrame, type AuctionCue} from '../audio';

const clips = (Object.keys(effects) as EffectId[]).filter((id) => id.startsWith('auction.'));
const cues: Partial<Record<AuctionCue, EffectId>> = {
  lot: 'auction.lot', round: 'auction.round', extra: 'auction.extra',
  tick: 'auction.tick', urgent: 'auction.urgent', sold: 'auction.sold',
  unsold: 'auction.unsold', cancelled: 'auction.cancelled',
};

export function useAuctionAudio(frame: AudioFrame, snapshot: boolean, createdAt: string) {
  const audio = useAudio();
  const previous = useRef<AudioFrame | undefined>(undefined);
  const countdown = useRef<AbortController | null>(null);
  const session = useRef<AbortController | null>(null);
  const {view, finished} = frame;
  const {match_id: matchId, lot} = view;

  useEffect(() => {
    if (finished) return;
    // 随机生成的对局编号决定曲目，重连、换轮、换拍品都沿用同一首。
    const track = matchId.charCodeAt(0) % 2 ? 'auction.warehouse' : 'auction.night';
    void audio.playMusic(track);
    void audio.preload(clips);
    return () => {
      audio.stopMusic(450);
      audio.release(clips);
    };
  }, [audio, matchId, finished]);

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
      document.removeEventListener('visibilitychange', reset);
    };
  }, []);

  useEffect(() => {
    const last = previous.current;
    const prev = snapshot && last?.view !== view ? undefined : last;
    previous.current = frame;
    const {musicScale, cues: events} = auctionFeedback(prev, frame);
    const signal = session.current?.signal;
    if (!finished) audio.setMusicScale(musicScale);
    if (!last && !finished && lot === 1 && view.round === 1 && !view.self.submitted &&
        view.phase === 'bidding' && Math.abs(Date.now() - Date.parse(createdAt)) < 2500) {
      void audio.play('auction.lot', signal);
    }
    for (const event of events) {
      const id = cues[event];
      const tick = event === 'tick' || event === 'urgent';
      if (id) void audio.play(id, tick ? countdown.current?.signal : signal);
    }
  }, [audio, createdAt, finished, frame, lot, snapshot, view]);

  // 只认本次出价请求成功，避免推送和 HTTP 回包各响一次。
  return (amount: number) => {
    const latest = previous.current;
    if (!session.current || !latest || latest.finished || latest.view.match_id !== matchId ||
      latest.view.round !== view.round || latest.view.phase !== 'bidding') return;
    countdown.current?.abort();
    void audio.play(amount ? 'auction.bid' : 'auction.pass', session.current.signal);
  };
}
