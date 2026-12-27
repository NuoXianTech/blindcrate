/** 基点, 倍率和比例都按它存储 */
export const BASIS_POINTS = 10000;

/** 基点格式化为倍数, 如 16000 -> "1.6" */
export function formatRatio(bp: number) {
  return (bp / BASIS_POINTS).toFixed(1);
}

/** 基点格式化为百分比, 如 7500 -> "75%" */
export function formatRate(bp: number) {
  return `${(bp / 100).toLocaleString('zh-CN', {maximumFractionDigits: 2})}%`;
}
