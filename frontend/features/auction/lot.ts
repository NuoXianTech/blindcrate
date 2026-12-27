/** 仓库中的拍品, 只用到判断进度的字段 */
interface LotLike {
  lot_no: number;
  outcome: string;
  winner_seat: number;
  price: number;
}

/** 当前拍品, 与 view.lot 对应 */
export function currentLot<L extends LotLike>(view: { lot: number; lots: L[] }): L {
  return view.lots[view.lot - 1];
}

/** 座位 seat 已拿下的拍品的成交价之和, 由已公开的成交结果算出, 所有人都能算 */
export function seatSpent(lots: LotLike[], seat: number) {
  return lots.reduce((sum, l) => sum + (l.outcome === 'sold' && l.winner_seat === seat ? l.price : 0), 0);
}
