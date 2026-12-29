'use client';

import {useCallback, useEffect, useMemo, useState} from 'react';
import Link from 'next/link';
import {SearchX} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Skeleton} from '@/components/ui/skeleton';
import {useAuth} from '@/features/auth';
import {useCountdown} from '@/hooks/use-countdown';
import {useBlockLeave} from '@/hooks/use-navigation-lock';
import {auctionSync} from './sync';
import {useAuctionAudio} from './hooks/use-auction-audio';
import {useScan} from '@/features/auction/hooks/use-scan';
import {useWsConnected, useWsEvent} from '@/hooks/use-ws';
import {ROUTES} from '@/lib/access';
import {currentLot} from '@/features/auction/lot';
import {WalletService} from '@/lib/services/wallet';
import {AuctionService, AUCTION_MESSAGES, type AuctionView} from '@/lib/services/auction';
import {ApiError, toErrorMessage} from '@/lib/services/core';
import {MatchService, MATCH_MESSAGES, MATCH_STATUS, type MatchView} from '@/lib/services/match';
import {formatAmount} from '@/lib/utils';
import {AuctionHeader} from './AuctionHeader';
import {BidHistory} from './BidHistory';
import {BidPanel} from './BidPanel';
import {HostPanel} from './HostPanel';
import {IntelResult, intelPieces} from './IntelResult';
import {ItemBar} from './ItemBar';
import {LotStrip} from './LotStrip';
import {ResultPanel} from './ResultPanel';
import {SeatList} from './SeatList';
import {Depot} from './Depot';

/** 阶段到期后还没收到推送时, 每隔这么久重新拉取一次 */
const STALE_RELOAD_MS = 3000;

/** 只采用 version 不比现有的旧的数据, 推送可能乱序 */
function newer<T extends { version: number }>(prev: T | null, next: T): T {
  return prev && prev.version > next.version ? prev : next;
}

type TableView = AuctionView & {receivedAt: number; snapshot?: boolean};

// 同一阶段出价和道具不会增加对局版本，旧的 HTTP 回复不能覆盖个人推送。
function newerAuction(prev: TableView | null, next: TableView) {
  if (!prev || prev.match_id !== next.match_id) return next;
  if (prev.version === next.version &&
      ((prev.self.submitted && !next.self.submitted) || prev.self.uses.length > next.self.uses.length)) {
    return prev;
  }
  return newer(prev, next);
}

/**
 * 拍卖桌: 拍品进度、当前拍品(或点开查看的其他拍品)的货仓、座位、出价和结算
 * 以 auction:updated 和 match:updated 推送为准; 推送不保证送达, 连上 WebSocket 后和阶段到期后迟迟没有推送时重新拉取
 */
export function AuctionMain({matchId}: { matchId: string }) {
  const {user} = useAuth();
  const connected = useWsConnected();
  const [view, setView] = useState<TableView | null>(null);
  const [match, setMatch] = useState<MatchView | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [decimals, setDecimals] = useState(0);

  const receive = useCallback((next: AuctionView, snapshot = false) => {
    const receivedAt = Date.now();
    setView((prev) => newerAuction(prev, {...next, receivedAt, snapshot}));
  }, []);

  const load = useCallback(async (snapshot = false) => {
    if (!user) return;
    try {
      const [auction, matchView] = await Promise.all([AuctionService.getAuction(matchId), MatchService.getMatch(matchId)]);
      receive(auction, snapshot);
      setMatch((prev) => newer(prev, matchView));
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        setNotFound(true);
        return;
      }
      toast.error(toErrorMessage(err));
    }
  }, [matchId, receive, user]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 进入对局和重连后拉取最新状态
    void load(true);
  }, [connected, load]);

  const currency = view?.venue.bid_currency;
  useEffect(() => {
    if (!user || !currency) return;
    WalletService.listBalances()
        .then((data) => setDecimals(data.balances.find((b) => b.currency === currency)?.decimals ?? 0))
        .catch(() => {
          // 只影响金额的小数位, 失败时按整数展示
        });
  }, [currency, user]);

  useWsEvent<AuctionView>(AUCTION_MESSAGES.updated, (data) => {
    if (data.match_id === matchId) receive(data);
  });

  useWsEvent<MatchView>(MATCH_MESSAGES.updated, (data) => {
    if (data.id === matchId) setMatch((prev) => newer(prev, data));
  });

  const {status, outOfSync} = auctionSync(match, view);
  const remaining = useCountdown(status === MATCH_STATUS.playing ? view?.phase_ends_at ?? null : null);
  // 结束后没有阶段截止时间，两路推送只收到一路时也要补拉。
  const stale = outOfSync || remaining === 0;

  useEffect(() => {
    if (!stale) return;
    const timer = setInterval(() => void load(), STALE_RELOAD_MS);
    return () => clearInterval(timer);
  }, [stale, load]);

  if (notFound) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 px-4 text-center">
        <SearchX className="size-10 text-muted-foreground" />
        <h1 className="text-xl font-bold">找不到这局对局</h1>
        <p className="text-sm text-muted-foreground">对局不存在, 或者你不是这局的玩家</p>
        <Button asChild>
          <Link href={ROUTES.gameHome}>返回大厅</Link>
        </Button>
      </div>
    );
  }

  if (!view || !match) {
    return <AuctionSkeleton />;
  }

  return (
    <AuctionTable
      view={view}
      match={match}
      status={status}
      decimals={decimals}
      remaining={remaining}
      onView={receive}
    />
  );
}

/** 拍卖桌还没加载时的占位 */
function AuctionSkeleton() {
  return (
    <div className="mx-auto grid w-full max-w-6xl gap-4 p-4 lg:grid-cols-[1fr_380px]">
      <Skeleton className="aspect-square rounded-xl" />
      <div className="flex flex-col gap-4">
        <Skeleton className="h-32 rounded-xl" />
        <Skeleton className="h-56 rounded-xl" />
      </div>
    </div>
  );
}

/** 加载完的拍卖桌, 当前拍品的开箱扫描进度在这里算一次, 货仓、座位和结算按同一进度揭晓 */
function AuctionTable({view, match, status, decimals, remaining, onView}: {
  view: TableView;
  match: MatchView;
  status: string;
  decimals: number;
  remaining: number | null;
  /** 出价和用道具后返回的最新视角 */
  onView: (view: AuctionView) => void;
}) {
  const [sharedMatch, setSharedMatch] = useState<string | null>(null);
  const current = currentLot(view);
  // 点开查看的其他拍品; 开拍下一个拍品时回到当前拍品, 免得错过出价
  const [picked, setPicked] = useState<{ lot: number; during: number } | null>(null);
  const lot = (picked && picked.during === view.lot && view.lots[picked.lot - 1]) || current;
  const viewing = lot.lot_no !== current.lot_no;
  // 情报只对用在的拍品有意义, 只看查看的拍品的
  const uses = useMemo(() => view.self.uses.filter((u) => u.lot_no === lot.lot_no), [view.self.uses, lot.lot_no]);
  // 格子可以属于别的拍品(如提前看到的下一个拍品), 从全部用过的道具里找
  const intel = useMemo(() => intelPieces(view.self.uses, lot.lot_no), [view.self.uses, lot.lot_no]);
  const finished = status !== MATCH_STATUS.playing;
  const [skippedMatch, setSkippedMatch] = useState<string | null>(null);
  const skipped = skippedMatch === view.match_id;
  const currentScan = useScan(current, view.venue.bid_currency, view.receivedAt, skipped);
  // 其他拍品不播放扫描: 之前的早已扫完, 之后的还没开拍
  const otherScan = useScan(lot, view.venue.bid_currency);
  const scan = viewing ? otherScan : currentScan;
  const agent = match.players.some((p) => p.seat === view.self.seat && p.is_agent);
  const shared = agent && sharedMatch === view.match_id;
  const confirmBid = useAuctionAudio({
    view, finished: view.status !== MATCH_STATUS.playing, viewing, skipped, locked: agent && !shared,
    seconds: Math.ceil((remaining ?? 0) / 1000), done: currentScan.done, scanning: currentScan.scanning,
  }, !!view.snapshot, match.created_at);
  const settled = lot.outcome !== '';
  useBlockLeave(!finished, () => toast.info('对局进行中, 结束后才能返回大厅'));

  return (
    <>
      <AuctionHeader view={view} status={status} remaining={remaining} />
      <main className="flex-1 overflow-y-auto">
        <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 p-4">
          {view.lot_count > 1 && (
            <LotStrip
              view={view}
              players={match.players}
              decimals={decimals}
              scan={currentScan}
              shown={lot.lot_no}
              onSelect={(lotNo) => setPicked(lotNo === view.lot ? null : {lot: lotNo, during: view.lot})}
            />
          )}
          <div className="grid gap-6 lg:grid-cols-[1fr_380px]">
            <Depot key={`lot:${lot.lot_no}`} view={view} lot={lot} decimals={decimals} scan={scan} intel={intel} />
            <div className="flex flex-col gap-4">
              {viewing && (
                <div className="flex items-center justify-between gap-2 rounded-lg border border-primary/60 bg-card px-3 py-2 text-sm">
                  <span>
                    正在查看拍品 {lot.lot_no}
                    <span className="text-muted-foreground">
                      {finished ? ` · 最后一个是拍品 ${current.lot_no}` : ` · 拍品 ${current.lot_no} ${current.outcome ? '开箱中' : '竞拍中'}`}
                    </span>
                  </span>
                  <Button size="sm" onClick={() => setPicked(null)}>回到拍品 {current.lot_no}</Button>
                </div>
              )}
              <SeatList view={view} lot={lot} players={match.players} decimals={decimals} revealed={scan.complete} />
              {agent && !finished && (
                <section className="flex flex-wrap items-center justify-between gap-2 rounded-xl border bg-card p-3">
                  <div className="text-sm">
                    <p className="font-medium">{shared ? '与智能体共同操作' : '智能体对局 · 仅观看'}</p>
                    <p className="text-xs text-muted-foreground">{shared ? '每轮以先提交的出价为准' : '已锁定出价和道具，解锁后智能体仍可操作'}</p>
                  </div>
                  <Button size="sm" variant="outline" onClick={() => setSharedMatch(shared ? null : view.match_id)}>
                    {shared ? '锁定操作' : '开启共同操作'}
                  </Button>
                </section>
              )}
              {settled ? (
                <ResultPanel
                  view={view}
                  lot={lot}
                  players={match.players}
                  decimals={decimals}
                  scan={scan}
                  onSkip={() => setSkippedMatch(view.match_id)}
                />
              ) : finished ? (
                <p className="text-sm text-muted-foreground">正在同步结算结果…</p>
              ) : viewing ? (
                <p className="rounded-xl border bg-card p-4 text-sm text-muted-foreground">
                  这个拍品还没开拍, 起拍价 {formatAmount(lot.start_price, decimals)}; 轮到它时会自动回到出价
                </p>
              ) : (
                (!agent || shared) && <BidPanel shared={shared} key={`bid:${view.round}`} view={view} lot={lot} decimals={decimals} onBid={(next, amount) => {
                  confirmBid(amount);
                  onView(next);
                }} />
              )}
              <BidHistory view={view} lot={lot} players={match.players} decimals={decimals} />
              <HostPanel view={view} lot={lot} />
              {(!agent || shared) && !finished && !settled && !viewing && view.venue.max_uses > 0 && <ItemBar shared={shared} key={`items:${view.match_id}`} view={view} lot={lot} onUse={onView} />}
              {uses.length > 0 && (
                <section className="flex flex-col gap-2">
                  <h2 className="flex items-center justify-between text-sm font-medium">
                    这个拍品的情报
                    <span className="text-xs font-normal text-muted-foreground">仅自己可见</span>
                  </h2>
                  <ul className="flex flex-col gap-1.5">
                    {[...uses].reverse().map((u) => (
                      <li key={`${u.round}-${u.item_id}`} className="flex flex-col gap-1.5 rounded-lg border bg-card px-3 py-2 text-sm">
                        <span className="flex items-center justify-between gap-2">
                          <span className="font-medium">{u.name}</span>
                          <span className="text-xs text-muted-foreground">第 {u.round - lot.first_round + 1} 轮</span>
                        </span>
                        <IntelResult intel={u.result} currency={view.venue.bid_currency} decimals={decimals} />
                      </li>
                    ))}
                  </ul>
                </section>
              )}
            </div>
          </div>
        </div>
      </main>
    </>
  );
}
