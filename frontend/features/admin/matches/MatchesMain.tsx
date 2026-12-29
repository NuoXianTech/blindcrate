'use client';

import {useEffect, useState} from 'react';
import {useSearchParams} from 'next/navigation';
import {Search, X} from 'lucide-react';
import {toast} from 'sonner';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableCell, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {MODES, modeLabel, parseMode, type ModeKind} from '@/features/auction/mode';
import {isMatchId} from '@/lib/match-id';
import {MatchAdminService} from '@/lib/services/match/admin';
import {VenueAdminService} from '@/lib/services/venue/admin';
import {WalletAdminService} from '@/lib/services/wallet/admin';
import {MATCH_STATUS, type AdminMatch} from '@/lib/services/match';
import type {AdminVenue} from '@/lib/services/venue';
import type {Currency} from '@/lib/services/wallet';
import {formatDateTime, parseID} from '@/lib/utils';
import {CancelMatchDialog} from './CancelMatchDialog';
import {ALL, PAGE_SIZE, STATUS_LABELS, phaseLabel} from './constants';
import {MatchDetailDialog} from './MatchDetailDialog';

/** 地图筛选下拉框中最多列出的地图数 */
const VENUE_LIMIT = 100;

/**
 * 按公开编号、状态、模式、地图和玩家筛选对局, 查看详情, 取消卡住的对局
 * 可从可疑名单带 ?user_id=&other_id= 跳转过来, 查看两个人一起打的对局
 */
export function MatchesMain() {
  const searchParams = useSearchParams();
  const [source, setSource] = useState(ALL);
  const [status, setStatus] = useState(ALL);
  const [kind, setKind] = useState(ALL);
  const [venue, setVenue] = useState(ALL);
  const [userID, setUserID] = useState(() => parseID(searchParams.get('user_id')));
  const [userInput, setUserInput] = useState(userID?.toString() ?? '');
  const [otherID, setOtherID] = useState(() => parseID(searchParams.get('other_id')));
  const [venues, setVenues] = useState<AdminVenue[]>([]);
  const [currencies, setCurrencies] = useState<Currency[]>([]);
  const [viewing, setViewing] = useState<AdminMatch | null>(null);
  const [cancelling, setCancelling] = useState<AdminMatch | null>(null);

  const {isAdmin, data, loading, current, setCurrent, keywordInput, setKeywordInput, handleSearch, reload} = useAdminList(
      ({current, keyword}) => MatchAdminService.listMatches({
        current,
        size: PAGE_SIZE,
        public_id: keyword || undefined,
        status: status === ALL ? undefined : status,
        prefix: kind === ALL ? undefined : kind,
        suffix: venue === ALL ? undefined : venue,
        user_id: userID,
        other_id: otherID,
        agent_only: source === 'agent' || undefined,
      }),
      [status, kind, venue, userID, otherID, source],
  );

  useEffect(() => {
    if (!isAdmin) return;
    VenueAdminService.listVenues({current: 1, size: VENUE_LIMIT})
        .then((res) => setVenues(res.venues))
        .catch(() => {
          // 只影响地图筛选的选项和地图名称
        });
    WalletAdminService.listCurrencies()
        .then((res) => setCurrencies(res.currencies))
        .catch(() => {
          // 只影响金额的小数位, 失败时按整数展示
        });
  }, [isAdmin]);

  const handleFilter = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const publicID = keywordInput.trim();
    if (publicID && !isMatchId(publicID)) {
      toast.error('请输入完整的 22 位对局公开编号');
      return;
    }
    const value = userInput.trim();
    if (value && !/^\d+$/.test(value)) {
      toast.error('用户 ID 只能填数字');
      return;
    }
    handleSearch(e);
    setUserID(value ? Number(value) : undefined);
  };
  const changeFilter = (set: (value: string) => void) => (value: string) => {
    set(value);
    setCurrent(1);
  };
  const venueName = (code: string) => venues.find((v) => v.code === code)?.name ?? code;
  const decimalsOf = (currency: string) => currencies.find((c) => c.code === currency)?.decimals ?? 0;

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-2xl font-bold">对局管理</h1>

      <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
        <form onSubmit={handleFilter} className="flex flex-wrap items-center gap-2 sm:mr-auto">
          <Input
            placeholder="对局公开编号"
            aria-label="对局公开编号"
            autoCapitalize="none"
            spellCheck={false}
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            className="font-mono sm:w-60"
          />
          <Input
            inputMode="numeric"
            placeholder="玩家的用户 ID"
            aria-label="玩家的用户 ID"
            value={userInput}
            onChange={(e) => setUserInput(e.target.value)}
            className="flex-1 sm:w-40 sm:flex-none"
          />
          <Button type="submit" variant="secondary">
            <Search />
            筛选
          </Button>
          {otherID !== undefined && (
            <Badge variant="secondary" className="h-9 gap-1 px-3">
              且与 #{otherID} 同局
              <button
                type="button"
                className="cursor-pointer text-muted-foreground hover:text-foreground"
                aria-label="取消同局筛选"
                onClick={() => {
                  setOtherID(undefined);
                  setCurrent(1);
                }}
              >
                <X className="size-3.5" />
              </button>
            </Badge>
          )}
        </form>
        <Select value={source} onValueChange={changeFilter(setSource)}>
          <SelectTrigger className="sm:w-36" aria-label="对局来源">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部对局</SelectItem>
            <SelectItem value="agent">智能体参与</SelectItem>
          </SelectContent>
        </Select>
        <Select value={status} onValueChange={changeFilter(setStatus)}>
          <SelectTrigger className="sm:w-32" aria-label="状态">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部状态</SelectItem>
            {Object.entries(STATUS_LABELS).map(([value, s]) => (
              <SelectItem key={value} value={value}>
                {s.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={kind} onValueChange={changeFilter(setKind)}>
          <SelectTrigger className="sm:w-32" aria-label="模式">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部模式</SelectItem>
            {(Object.keys(MODES) as ModeKind[]).map((k) => (
              <SelectItem key={k} value={k}>
                {MODES[k].label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={venue} onValueChange={changeFilter(setVenue)}>
          <SelectTrigger className="sm:w-44" aria-label="地图">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL}>全部地图</SelectItem>
            {venues.map((v) => (
              <SelectItem key={v.code} value={v.code}>
                {v.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>ID / 公开编号</TableHead>
              <TableHead>模式</TableHead>
              <TableHead>地图</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>阶段</TableHead>
              <TableHead>玩家</TableHead>
              <TableHead>开始时间</TableHead>
              <TableHead className="w-0" />
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={8} />
            ) : data?.matches.length ? (
              data.matches.map((m) => (
                <MatchRow key={m.id} match={m} venueName={venueName} onView={setViewing} onCancel={setCancelling} />
              ))
            ) : (
              <TableEmpty colSpan={8}>没有对局</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <MatchDetailDialog
        match={viewing}
        venueName={venueName}
        decimalsOf={decimalsOf}
        onClose={() => setViewing(null)}
        onCancel={setCancelling}
      />
      <CancelMatchDialog
        match={cancelling}
        onClose={() => setCancelling(null)}
        onSaved={() => {
          setViewing(null);
          void reload();
        }}
      />
    </div>
  );
}

/**
 * 对局列表中的一局
 */
function MatchRow({match: m, venueName, onView, onCancel}: {
  match: AdminMatch;
  venueName: (code: string) => string;
  onView: (match: AdminMatch) => void;
  onCancel: (match: AdminMatch) => void;
}) {
  const parsed = parseMode(m.mode);
  const status = STATUS_LABELS[m.status];
  const humans = m.players.filter((p) => !p.is_bot);
  const bots = m.players.length - humans.length;

  return (
    <TableRow>
      <TableCell className="font-mono">
        #{m.id}
        <span className="block select-all text-xs text-muted-foreground">{m.public_id}</span>
      </TableCell>
      <TableCell>{modeLabel(m.mode)}</TableCell>
      <TableCell className="max-w-40 truncate">{parsed ? venueName(parsed.venue) : m.mode}</TableCell>
      <TableCell>
        <Badge variant={status?.variant ?? 'outline'}>{status?.label ?? m.status}</Badge>
      </TableCell>
      <TableCell className="text-muted-foreground">{phaseLabel(m)}</TableCell>
      <TableCell className="max-w-56">
        <span className="block truncate" title={humans.map((p) => `${p.nickname} #${p.user_id}`).join(', ')}>
          {humans.map((p) => p.nickname).join(', ') || '-'}
          {bots > 0 && <span className="text-muted-foreground"> + {bots} 人机</span>}
        </span>
      </TableCell>
      <TableCell className="text-muted-foreground">{formatDateTime(m.created_at)}</TableCell>
      <TableCell>
        <div className="flex justify-end gap-1">
          <Button variant="ghost" size="sm" onClick={() => onView(m)}>
            详情
          </Button>
          {m.status === MATCH_STATUS.playing && (
            <Button variant="ghost" size="sm" className="text-destructive" onClick={() => onCancel(m)}>
              取消
            </Button>
          )}
        </div>
      </TableCell>
    </TableRow>
  );
}
