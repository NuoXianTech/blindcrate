'use client';

import {useEffect, useMemo, useRef, useState} from 'react';
import {Ban, Eye, Megaphone} from 'lucide-react';
import {motion, useReducedMotion} from 'motion/react';
import {cn} from 'cn';
import {ItemImage} from '@/features/item';
import {CollectibleInspectModal, resolveInspectPreset, shouldAutoInspect, type InspectableCollectible} from '@/features/inspect';
import {CurrencyIcon} from '@/features/wallet';
import {useQualities} from '@/features/site';
import type {Scan} from '@/features/auction/hooks/use-scan';
import {cellKey} from '@/features/auction/scan';
import {formatRate} from '@/features/auction/format';
import {AUCTION_PHASE, HOST_HINT, type AuctionAdminView, type AuctionPublicView, type AuctionView, type LotView, type PieceIntel} from '@/lib/services/auction';
import {formatAmount} from '@/lib/utils';

/** 首轮和再次扫描时扫描线走完整个货仓的时长, 秒 */
const OUTLINE_SWEEP_S = 1.6;
/** 道具扫出轮廓时扫描线走完一件的时长, 秒 */
const CELL_SWEEP_S = 0.6;
/** 道具扫出名称和外观时金色扫描线走完一件的时长, 秒 */
const GOLD_SWEEP_S = 0.9;
/** 播放过的货仓扫描(对局:拍品:轮次), 存在 sessionStorage, 刷新和重连后不再播放 */
const SWEPT_KEY = 'auction:outline-swept';
/** 玩家完成或主动关闭自动检视的拍品 */
const INSPECTED_KEY = 'auction:inspected-lot';
/** 自动检视时，每件藏品在入场动画后至少留一秒查看 */
const INSPECT_VIEW_MS = 1000;

/** 格子在货仓中的位置, 按百分比 */
function cellStyle(c: { x: number; y: number; width: number; height: number }, grid: { width: number; height: number }) {
  return {
    left: `${(c.x / grid.width) * 100}%`,
    top: `${(c.y / grid.height) * 100}%`,
    width: `${(c.width / grid.width) * 100}%`,
    height: `${(c.height / grid.height) * 100}%`,
  };
}

/** 这次扫描是否已经播放过, key 为 对局:拍品:轮次 */
function swept(key: string) {
  try {
    return (sessionStorage.getItem(SWEPT_KEY) ?? '').split(',').includes(key);
  } catch {
    return true;
  }
}

/** 记下这次扫描已经播放过, 只保留最近几个 */
function markSwept(key: string) {
  try {
    const ids = (sessionStorage.getItem(SWEPT_KEY) ?? '').split(',').filter(Boolean);
    sessionStorage.setItem(SWEPT_KEY, [...ids.slice(-19), key].join(','));
  } catch {
    // 无痕模式等不能写 sessionStorage 时每次进入都播放
  }
}

/**
 * 迷雾中的一件藏品: 只看得到轮廓(占的格子), 知道品质时顶部显示品质色
 */
function FogCell({quality, className, children}: { quality?: number; className?: string; children?: React.ReactNode }) {
  const {qualityOf} = useQualities();
  return (
    <div className={cn('relative size-full overflow-hidden rounded-md border border-dashed border-muted-foreground/40 bg-muted/70', className)}>
      {!!quality && <span className={cn('absolute inset-x-0 top-0 h-1', qualityOf(quality).bar)} />}
      {children}
    </div>
  );
}

/** 主持人指认这件藏品时的标记, 品质色为主持人说的品质, 可能说错 */
function HintMark({quality}: { quality: number }) {
  const q = useQualities().qualityOf(quality);
  return (
    <span className="absolute top-1 right-1 flex items-center" title={`主持人说这件是${q.name}, 可能说错`}>
      <Megaphone className={cn('size-3.5', q.text)} aria-label="主持人指认" />
    </span>
  );
}

/**
 * 道具扫出名称和外观的一件藏品: 金色扫描线扫过后显示外观、名称和品质, 只有自己看得到
 */
function NamedCell({intel, animate}: { intel: PieceIntel; animate: boolean }) {
  const q = useQualities().qualityOf(intel.quality);
  return (
    <div
      title={`仅自己可见: ${intel.name} · ${q.name}`}
      className="relative flex size-full items-center justify-center overflow-hidden rounded-md border border-primary/60 bg-card glow"
    >
      <span className={cn('absolute inset-x-0 top-0 z-10 h-1', q.bar)} />
      <motion.div
        className="absolute inset-0 flex flex-col items-center justify-center gap-0.5 p-1 text-center"
        initial={animate ? {opacity: 0} : false}
        animate={{opacity: 1}}
        transition={{delay: GOLD_SWEEP_S * 0.6, duration: 0.4}}
      >
        <ItemImage item={{name: intel.name ?? '', image_url: intel.image_url ?? ''}} className="min-h-0 flex-1 p-0.5" />
        <span className={cn('line-clamp-1 text-[10px] leading-tight', q.text)}>{intel.name}</span>
      </motion.div>
      <Eye className="absolute bottom-0.5 left-1 size-3 text-primary" aria-label="仅自己可见" />
      {animate && (
        <>
          <motion.span
            className="pointer-events-none absolute inset-x-0 top-0 bg-primary/20"
            initial={{height: '0%', opacity: 1}}
            animate={{height: '100%', opacity: 0}}
            transition={{duration: GOLD_SWEEP_S, ease: 'easeInOut'}}
          />
          <motion.span
            className="pointer-events-none absolute inset-x-0 h-0.5 bg-primary shadow-[0_0_8px_var(--color-primary)]"
            initial={{top: '0%', opacity: 1}}
            animate={{top: '100%', opacity: 0}}
            transition={{duration: GOLD_SWEEP_S, ease: 'easeInOut'}}
          />
        </>
      )}
    </div>
  );
}

/** 道具确定没有藏品的一个格子, 只有自己看得到 */
function EmptyCell() {
  return (
    <div
      title="仅自己可见: 这一格没有藏品"
      className="flex size-full items-center justify-center rounded-md border border-dashed border-primary/40 text-muted-foreground"
    >
      <Ban className="size-3.5" aria-label="没有藏品" />
    </div>
  );
}

/** 道具给格子加的短标注, 如 "最贵" */
function NoteMark({note}: { note: string }) {
  return (
    <span className="absolute right-1 bottom-0.5 rounded bg-primary px-1 text-[10px] leading-tight text-primary-foreground" title={`仅自己可见: ${note}`}>
      {note}
    </span>
  );
}

/** 出价时看到的一件藏品: 货仓扫描公开的轮廓, 或道具私下扫出的 */
interface SeenCell {
  key: string;
  x: number;
  y: number;
  width: number;
  height: number;
  /** 货仓扫描扫出的轮廓, 所有人都看得到 */
  public: boolean;
  /** 在拍品的第几轮扫出, 只有公开的轮廓有 */
  round?: number;
  /** 自己用道具看到的, 只有自己看得到 */
  intel?: PieceIntel;
  /** 主持人指认这件时说的品质 */
  hint?: number;
}

/** 出价时拍品里看得到的藏品: 货仓扫描扫出的轮廓加上自己的情报, 按位置从上到下、从左到右 */
function seenCells(view: AuctionPublicView, lot: LotView, intel?: Map<string, PieceIntel>): SeenCell[] {
  const cells = new Map<string, SeenCell>();
  for (const f of lot.footprints) {
    cells.set(cellKey(f), {key: cellKey(f), ...f, public: true});
  }
  for (const [key, p] of intel ?? []) {
    const prev = cells.get(key);
    // 空格子上不会有藏品, 与公开的轮廓冲突时以轮廓为准
    if (p.empty && prev) continue;
    cells.set(key, {key, x: p.x, y: p.y, width: p.width, height: p.height, public: !!prev?.public, round: prev?.round, intel: p});
  }
  for (const h of view.host?.hints ?? []) {
    if (h.lot_no !== lot.lot_no) continue;
    const cell = h.kind === HOST_HINT.piece ? cells.get(cellKey(h)) : undefined;
    if (cell) cell.hint = h.quality;
  }
  return [...cells.values()].sort((a, b) => a.y - b.y || a.x - b.x);
}

/**
 * 一个拍品的货仓: 只公开货仓大小和扫出的几件藏品的轮廓, 件数、品质和名称直到开箱都不公开;
 * 第 1 轮扫描一次, 之后每隔几轮再扫描一次(见地图规则的 rescan_every), 每次播放扫描线, 新扫出的轮廓随扫描线出现;
 * 道具扫出的藏品只有自己看得到, 扫出名称和外观时播放金色扫描;
 * 开箱后按扫描顺序逐件扫描, 扫到时才显示轮廓、外观和回收价, 货仓价值随扫描累加
 */
export function Depot({view, lot, decimals, scan, intel}: {
  view: AuctionView | AuctionAdminView;
  /** 展示的拍品, 换拍品时需要换 key 重新挂载 */
  lot: LotView;
  decimals: number;
  /** 这个拍品的开箱扫描进度, 见 useScan */
  scan: Scan;
  /** 自己在这个拍品上用道具看到的藏品, 按位置索引, 见 cellKey */
  intel?: Map<string, PieceIntel>;
}) {
  const reduced = useReducedMotion();
  const {qualities, qualityOf} = useQualities();
  const {grid} = lot;
  const currency = view.venue.bid_currency;
  const result = lot.outcome !== '';
  const [inspectQueue, setInspectQueue] = useState<InspectableCollectible[]>([]);
  const autoQueue = useRef<InspectableCollectible[] | null>(null);
  const cells = seenCells(view, lot, intel);
  const {rescan_every: every, rescan_rate: rescanRate} = view.venue;
  const rescans = every > 0 && rescanRate > 0;
  const live = view.phase === AUCTION_PHASE.bidding && view.lot === lot.lot_no;
  // 这一轮开始时是否扫描货仓: 第 1 轮, 以及之后每隔 every 轮
  const scanRound = live && (view.lot_round === 1 || (rescans && view.lot_round > 1 && (view.lot_round - 1) % every === 0)) ? view.lot_round : 0;
  const sweptKey = `${view.match_id}:${lot.lot_no}:${scanRound}`;
  // 扫描的那一轮刚开始时播放一次扫描线, 新扫出的轮廓随扫描线依次出现; sweepRound 为正在播放的那一轮, 0 表示不播放
  const [sweepRound, setSweepRound] = useState(() => (!reduced && scanRound > 0 && !swept(sweptKey) ? scanRound : 0));
  const [seenRound, setSeenRound] = useState(view.lot_round);
  if (seenRound !== view.lot_round) {
    setSeenRound(view.lot_round);
    setSweepRound(reduced ? 0 : scanRound);
  }
  // 进入时已经扫出的轮廓和名称不再播放扫描, 之后用道具新扫出的才播放
  const [outlined] = useState(() => new Set(cells.map((c) => c.key)));
  const outlines = cells.filter((c) => !c.intel?.empty);
  const [named] = useState(() => new Set(cells.filter((c) => c.intel?.name).map((c) => c.key)));

  useEffect(() => {
    if (sweepRound > 0) markSwept(sweptKey);
  }, [sweepRound, sweptKey]);

  // 下一次再扫描在拍品的第几轮, 之后没有或不是当前拍品时为 0; 加轮不一定有, 不提示
  const upcoming = rescans && live ? (Math.floor((view.lot_round - 1) / every) + 1) * every + 1 : 0;
  const nextScan = upcoming <= view.venue.rounds ? upcoming : 0;

  const pieces = useMemo(() => lot.pieces ?? [], [lot.pieces]);
  const known = new Set(outlines.map((c) => c.key));
  const inspectKey = `${view.match_id}:${lot.lot_no}`;

  // 开箱扫描完成后, 自动将本仓所有高品质藏品按品质/售价降序排入检视队列
  useEffect(() => {
    if (autoQueue.current || inspectQueue.length > 0) return;
    if (!result || !scan.complete || pieces.length === 0 || qualities.length === 0) return;
    try {
      const done = (sessionStorage.getItem(INSPECTED_KEY) ?? '').split(',').filter(Boolean);
      if (done.includes(inspectKey)) return;
    } catch {
      // 无痕模式等不能写 sessionStorage 时仍正常播放
    }
    const queue: InspectableCollectible[] = pieces
        .filter((p) => shouldAutoInspect(p.quality, qualities))
        .sort((a, b) => b.quality - a.quality || b.sell_price - a.sell_price)
        .map((p) => ({
          name: p.name,
          image_url: p.image_url,
          quality: p.quality,
          sell_price: p.sell_price,
          currency,
          decimals,
          width: p.width,
          height: p.height,
        }));
    if (queue.length === 0) return;
    // 下一件开拍会卸载当前货仓。时间不够时留到回看再播放，重连也只看实际剩余时间。
    if (view.phase === AUCTION_PHASE.reveal && view.lot < view.lot_count && view.phase_ends_at) {
      const needed = queue.reduce((sum, item) =>
        sum + INSPECT_VIEW_MS + (reduced ? 0 : resolveInspectPreset(item, qualityOf).introMs), 0);
      if (Date.parse(view.phase_ends_at) - Date.now() < needed) return;
    }
    autoQueue.current = queue;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setInspectQueue(queue);
  }, [result, scan.complete, pieces, qualities, inspectKey, currency, decimals, inspectQueue.length,
    view.phase, view.lot, view.lot_count, view.phase_ends_at, reduced, qualityOf]);

  const closeInspect = () => {
    if (inspectQueue === autoQueue.current) {
      try {
        const done = (sessionStorage.getItem(INSPECTED_KEY) ?? '').split(',').filter(Boolean);
        sessionStorage.setItem(INSPECTED_KEY, [...done.slice(-19), inspectKey].join(','));
      } catch {
        // 存储不可用时，autoQueue 仍可避免本次查看重复弹出。
      }
    }
    setInspectQueue([]);
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-2 text-sm">
        <span className="text-muted-foreground">
          拍品 {lot.lot_no} · 货仓 <span className="font-mono font-bold tabular-nums text-foreground">{grid.width}×{grid.height}</span>
          {result && scan.complete && (
            <>
              {' '}· 共 <span className="font-mono font-bold tabular-nums text-foreground">{pieces.length}</span> 件藏品
            </>
          )}
        </span>
        {result && (
          <span className="flex items-center gap-3">
            {!scan.complete && (
              <span className="text-muted-foreground">
                已扫描 <span className="font-mono tabular-nums text-foreground">{scan.done}</span> 件
              </span>
            )}
            <span className="flex items-center gap-1 font-mono font-bold tabular-nums">
              <CurrencyIcon currency={currency} className="size-4" />
              {formatAmount(scan.value, decimals)}
            </span>
          </span>
        )}
      </div>

      <div
        className="relative w-full overflow-hidden rounded-xl border bg-muted/30"
        style={{aspectRatio: `${grid.width} / ${grid.height}`}}
      >
        {/* 格子线 */}
        <div
          className="absolute inset-0 grid"
          style={{gridTemplateColumns: `repeat(${grid.width}, 1fr)`, gridTemplateRows: `repeat(${grid.height}, 1fr)`}}
          aria-hidden
        >
          {Array.from({length: grid.width * grid.height}, (_, i) => (
            <div key={i} className="border-[0.5px] border-border/40" />
          ))}
        </div>

        {result ?
          pieces.map((p, i) => {
            const style = cellStyle(p, grid);
            // 还没扫到的藏品不显示, 出价时看到过轮廓的仍显示轮廓
            if (i > scan.done) {
              return known.has(cellKey(p)) ? (
                <div key={p.scan_order} className="absolute p-0.5" style={style}>
                  <FogCell />
                </div>
              ) : null;
            }
            if (i === scan.done) {
              const percent = `${scan.fraction * 100}%`;
              return (
                <div key={p.scan_order} className="absolute p-0.5" style={style}>
                  <FogCell>
                    <span className="absolute inset-0 rounded-md ring-2 ring-primary ring-inset" />
                    {!reduced && (
                      <>
                        <span className="absolute inset-x-0 top-0 bg-primary/15" style={{height: percent}} />
                        <span
                          className="absolute inset-x-0 h-0.5 bg-primary shadow-[0_0_8px_var(--color-primary)]"
                          style={{top: percent}}
                        />
                      </>
                    )}
                  </FogCell>
                </div>
              );
            }
            const q = qualityOf(p.quality);
            return (
              <motion.div
                key={p.scan_order}
                className="absolute cursor-pointer p-0.5"
                style={style}
                initial={reduced || !scan.scanning ? false : {opacity: 0, scale: 0.6}}
                animate={{opacity: 1, scale: 1}}
                transition={{duration: 0.35, ease: [0.22, 1, 0.36, 1]}}
                title={`${p.name} · ${q.name} · ${formatAmount(p.sell_price, decimals)} (点击检视)`}
                onClick={() => setInspectQueue([{
                  name: p.name,
                  image_url: p.image_url,
                  quality: p.quality,
                  sell_price: p.sell_price,
                  currency,
                  decimals,
                  width: p.width,
                  height: p.height,
                }])}
              >
                <div className="relative flex size-full items-center justify-center overflow-hidden rounded-md border bg-card transition-colors hover:border-primary/60">
                  <span className={cn('absolute inset-x-0 top-0 h-1', q.bar)} />
                  <ItemImage item={p} className="p-1" />
                </div>
              </motion.div>
            );
          }) :
          cells.map((c) => {
            const style = cellStyle(c, grid);
            if (c.intel?.empty) {
              return (
                <motion.div
                  key={`${c.key}:empty`}
                  className="absolute p-0.5"
                  style={style}
                  initial={reduced || outlined.has(c.key) ? false : {opacity: 0}}
                  animate={{opacity: 1}}
                >
                  <EmptyCell />
                </motion.div>
              );
            }
            if (c.intel?.name) {
              return (
                <div key={`${c.key}:named`} className="absolute p-0.5" style={style}>
                  <NamedCell intel={c.intel} animate={!reduced && !named.has(c.key)} />
                  {c.hint !== undefined && <HintMark quality={c.hint} />}
                  {c.intel.note && <NoteMark note={c.intel.note} />}
                </div>
              );
            }
            const quality = c.intel?.quality;
            const title = quality ?
              `仅自己可见: ${qualityOf(quality).name}` :
              c.public ?
                `${c.round && c.round > 1 ? `第 ${c.round} 轮` : '首轮'}扫出的轮廓, 品质和名称开箱前不公开` :
                '仅自己可见的轮廓, 品质和名称未知';
            // 这次扫描新扫出的轮廓随扫描线出现
            const sweeping = sweepRound > 0 && c.public && c.round === sweepRound;
            const scanned = !reduced && !c.public && !outlined.has(c.key);
            return (
              <motion.div
                key={c.key}
                className="absolute p-0.5"
                style={style}
                title={title}
                initial={sweeping ? {opacity: 0, scale: 0.92} : !reduced && !c.public ? {opacity: 0} : false}
                animate={{opacity: 1, scale: 1}}
                transition={{delay: sweeping ? (c.y / grid.height) * OUTLINE_SWEEP_S : 0, duration: 0.3}}
              >
                <FogCell quality={quality} className={cn(!c.public && 'border-primary/50')}>
                  {!c.public && <Eye className="absolute bottom-0.5 left-1 size-3 text-muted-foreground" aria-label="仅自己可见" />}
                  {scanned && (
                    <motion.span
                      className="pointer-events-none absolute inset-x-0 h-0.5 bg-foreground/60 shadow-[0_0_8px_var(--color-foreground)]"
                      initial={{top: '0%', opacity: 1}}
                      animate={{top: '100%', opacity: 0}}
                      transition={{duration: CELL_SWEEP_S, ease: 'easeInOut'}}
                    />
                  )}
                </FogCell>
                {c.hint !== undefined && <HintMark quality={c.hint} />}
                {c.intel?.note && <NoteMark note={c.intel.note} />}
              </motion.div>
            );
          })}

        {/* 货仓扫描线: 从上到下扫过整个货仓, 扫到的轮廓依次出现; 每次扫描重新挂载以再播放一次 */}
        {!result && sweepRound > 0 && (
          <motion.span
            key={sweepRound}
            className="pointer-events-none absolute inset-x-0 h-0.5 bg-foreground/60 shadow-[0_0_10px_var(--color-foreground)]"
            initial={{top: '0%', opacity: 1}}
            animate={{top: '100%', opacity: [1, 1, 0]}}
            transition={{duration: OUTLINE_SWEEP_S, ease: 'linear'}}
            aria-hidden
          />
        )}
      </div>

      {!result && lot.first_round === 0 && (
        <span className="text-xs text-muted-foreground">还没开拍, 开拍后才扫描首轮轮廓</span>
      )}
      {!result && lot.first_round > 0 && (
        <span className="text-xs text-muted-foreground">
          {lot.footprints.length > 0 ?
            `已扫出 ${lot.footprints.length} 件藏品的轮廓; ` :
            '还没有扫出轮廓; '}
          {view.venue.preview_rate > 0 && `首轮每件有 ${formatRate(view.venue.preview_rate)} 的概率被扫出, `}
          {rescans && `每 ${every} 轮再扫描一次, 还没扫出的每件有 ${formatRate(rescanRate)} 的概率被扫出`}
          {rescans && nextScan > 0 && ` (下次在第 ${nextScan} 轮)`}
          {(view.venue.preview_rate > 0 || rescans) && '; '}
          件数、品质和名称开箱前都不公开, 道具扫出的只有你看得到
        </span>
      )}
      <CollectibleInspectModal items={inspectQueue} onClose={closeInspect} />
    </div>
  );
}
