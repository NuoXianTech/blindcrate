/** 两路推送可能乱序，先用最新版本判断能否离开，再补齐缺失的玩家或拍品数据。 */
type Snapshot = {version: number; status: string};

export function auctionSync(match: Snapshot | null, view: Snapshot | null) {
  const latest = match && (!view || match.version > view.version) ? match : view;
  return {
    status: latest?.status ?? '',
    outOfSync: match?.version !== view?.version,
  };
}
