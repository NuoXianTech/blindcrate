/** 玩法代码为 <模式>:<地图代码>, 模式与后端 internal/apps/venue/constants.go 对应 */
export const MODES = {
  pve: {label: '人机', description: '1 名玩家对 3 个人机, 立即开局'},
  ai: {label: 'AI', description: '4 名玩家的智能体同场竞拍'},
  ranked: {label: '排位', description: '至少 2 名玩家, 等待 15 秒后由人机补齐'},
} as const;

// AI 专场的收益和局数计入人机统计。
export const STAT_MODES = ['pve', 'ranked'] as const;

export type ModeKind = keyof typeof MODES;

/** 拼出玩法代码 */
export function modeCode(kind: ModeKind, venueCode: string) {
  return `${kind}:${venueCode}`;
}

/** 拆开玩法代码, 不是暗拍的玩法返回 null */
export function parseMode(code: string): { kind: ModeKind; venue: string } | null {
  const [kind, venue] = code.split(':', 2);
  if (!venue || !(kind in MODES)) return null;
  return {kind: kind as ModeKind, venue};
}

/** 玩法的展示名称, 如 "人机" */
export function modeLabel(code: string) {
  const mode = parseMode(code);
  return mode ? MODES[mode.kind].label : code;
}
