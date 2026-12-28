import type {AuctionView} from '@/lib/services/auction';

export interface AudioFrame {
  view: AuctionView;
  finished: boolean;
  locked: boolean;
  viewing: boolean;
  seconds: number;
  done: number;
  scanning: boolean;
}

export type AuctionCue = 'lot' | 'round' | 'extra' | 'sold' | 'unsold' | 'cancelled' |
  'tick' | 'urgent' | 'item' | 'intel' | 'rescan' | 'scan' | 'complete';

export interface Feedback {
  cues: AuctionCue[];
  quality?: number;
  musicScale: number;
}

/** 只比较玩家当前视角和已展示的扫描进度。首次加载、重连时建立基线。 */
export function auctionFeedback(prev: AudioFrame | undefined, now: AudioFrame): Feedback {
  const {view, seconds, finished, locked, viewing, scanning, done} = now;
  const {self, lot, round, phase} = view;
  const current = view.lots[lot - 1];
  const waiting = !finished && !locked && phase === 'bidding' && self.can_bid && !self.submitted;
  const warningSeconds = Math.min(5, Math.floor(view.venue.round_seconds / 2));
  const urgent = waiting && seconds > 0 && seconds <= warningSeconds;
  const cues: AuctionCue[] = [];
  const result: Feedback = {cues, musicScale: scanning && !viewing ? 0.48 : urgent ? 0.65 : 1};
  if (!prev || prev.finished || prev.view.match_id !== view.match_id) return result;
  const old = prev.view;
  if (finished && current.outcome === 'cancelled') {
    if (old.lots[lot - 1]?.outcome !== 'cancelled') cues.push('cancelled');
    return result;
  }
  // 结算推送可能比扫描的最后一次定时刷新更早到达。
  if (finished && !(prev.scanning && lot === old.lot)) return result;
  if (lot !== old.lot) {
    if (phase === 'bidding') cues.push('lot');
    return result;
  }
  const before = old.lots[lot - 1];
  if (current.outcome && !before.outcome) {
    if (current.outcome === 'sold' || current.outcome === 'unsold' || current.outcome === 'cancelled') {
      cues.push(current.outcome);
    }
    if (scanning && !viewing) cues.push('scan');
    return result;
  }
  if (phase === 'bidding') {
    if (round !== old.round) {
      cues.push(view.lot_round > view.venue.rounds ? 'extra' : 'round');
      if (!viewing && current.footprints.length > before.footprints.length) cues.push('rescan');
    } else if (urgent && seconds < prev.seconds && !prev.locked && !prev.view.self.submitted) {
      cues.push(seconds <= 3 ? 'urgent' : 'tick');
    }
    if (!viewing && self.uses.length > old.self.uses.length) {
      const use = self.uses.at(-1);
      if (use?.lot_no === lot) {
        cues.push('item');
        if (use.result?.facts?.length || use.result?.pieces?.length) cues.push('intel');
      }
    }
  }
  if (!viewing && !prev.viewing && prev.scanning && done > prev.done) {
    // 多件同时揭晓只提示最高品质，绝不读取未扫到的品质。
    const revealed = current.pieces?.slice(prev.done, done);
    if (revealed?.length) result.quality = Math.max(...revealed.map((piece) => piece.quality));
    if (!scanning) cues.push('complete');
  }
  return result;
}

/** 为主提示留出起音时间，阶段结束时立即撤销尚未触发的次提示。 */
export function scheduleCue(signal: AbortSignal, play: () => void) {
  if (signal.aborted) return;
  const cancel = () => clearTimeout(timer);
  const timer = setTimeout(() => {
    signal.removeEventListener('abort', cancel);
    play();
  }, 180);
  signal.addEventListener('abort', cancel, {once: true});
}
