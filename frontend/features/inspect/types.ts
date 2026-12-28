/*
 * MIT License
 *
 * Copyright (c) 2026 nuoxi4n, NuoXianTech
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

/** 可进入检视台的通用藏品数据结构 (兼容货仓开箱与背包物品) */
export interface InspectableCollectible {
  /** 物品代码, 用于匹配专属检视预设 */
  code?: string;
  name: string;
  image_url: string;
  /** 品质等级 */
  quality: number;
  description?: string;
  /** 估值/出售价格 (最小单位) */
  sell_price?: number;
  /** 货币代码 */
  currency?: string;
  /** 货币小数位 */
  decimals?: number;
  /** 占格尺寸 */
  width?: number;
  height?: number;
}

/** 通用检视动画预设, 默认跟随品质颜色与特效, 可按 item code 注册专属覆写 */
export interface InspectPreset {
  /** 主氛围色 (#rrggbb), 默认取品质颜色 */
  accentColor: string;
  /** 是否启用炫彩流动渐变 (默认跟随品质 effect === 'rainbow') */
  rainbow: boolean;
  /** 入场过场时长 (毫秒) */
  introMs: number;
  /** 垂直光柱强度 (0 ~ 1) */
  beamIntensity: number;
  /** 漂浮与爆发粒子数量 */
  particleCount: number;
  /** 脉冲光环层数 */
  rings: number;
  /** 是否启用 3D 全息/金属扫光 */
  holographic: boolean;
  /** 左上角标题文案, 默认「藏品检视」 */
  badgeLabel: string;
}
