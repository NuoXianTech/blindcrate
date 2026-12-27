/** 暗拍阶段的名称 */
export const PHASES: Record<string, string> = {
  bidding: '出价',
  reveal: '开箱',
};

/** 结算结果的名称 */
export const OUTCOMES: Record<string, string> = {
  sold: '成交',
  unsold: '流拍',
  cancelled: '已取消',
};
