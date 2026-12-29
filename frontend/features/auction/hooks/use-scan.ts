'use client';

import {useEffect, useState} from 'react';
import {scanProgressAt, type ScanProgress} from '@/features/auction/scan';
import {AUCTION_OUTCOME, type LotView} from '@/lib/services/auction';

/** 扫描进度的刷新间隔, 毫秒 */
const SCAN_TICK_MS = 100;

/** 开箱扫描的状态 */
export interface Scan extends ScanProgress {
  /** 正在播放开箱扫描 */
  scanning: boolean;
  skipped: boolean;
  /** 全部扫完, 可以公开货仓价值、盈亏和名次; 还没结算时为 false */
  complete: boolean;
  /** 已扫完的藏品中出价货币的回收价之和 */
  value: number;
}

/**
 * 一个拍品的开箱扫描进度: 结算后按扫描顺序逐件扫描, 货仓价值随扫描累加, 全部扫完才算揭晓
 * 中途进入或重连时按结算时间恢复。回看和管理后台不传 receivedAt，直接展示全部藏品。
 */
export function useScan(lot: LotView, currency: string, receivedAt?: number, skipped = false): Scan {
  const settled = lot.outcome !== '';
  const scanFrom = lot.scan_from ? new Date(lot.scan_from).getTime() : null;
  const animate = settled && !skipped && receivedAt !== undefined && lot.outcome !== AUCTION_OUTCOME.cancelled && scanFrom !== null;
  const [now, setNow] = useState(() => Date.now());

  const pieces = lot.pieces ?? [];
  const progress = animate ?
    scanProgressAt(pieces.map((p) => p.scan_ms), scanFrom, now, receivedAt) :
    {done: pieces.length, fraction: 1};
  const value = pieces
      .slice(0, progress.done)
      .reduce((sum, p) => sum + (p.sell_currency === currency ? p.sell_price : 0), 0);
  const complete = settled && progress.done >= pieces.length;
  const scanning = animate && !complete;
  useEffect(() => {
    if (!scanning) return;
    const timer = setInterval(() => setNow(Date.now()), SCAN_TICK_MS);
    return () => clearInterval(timer);
  }, [scanning]);

  return {...progress, scanning, skipped, complete, value};
}
