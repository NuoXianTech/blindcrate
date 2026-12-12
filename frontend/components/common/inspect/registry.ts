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

import {QUALITY_EFFECT, type QualityStyle} from '@/lib/quality';
import type {InspectPreset, InspectableCollectible} from './types';

/** 通用默认检视参数 */
const DEFAULT_PRESET: Omit<InspectPreset, 'accentColor' | 'rainbow'> = {
  introMs: 1200,
  beamIntensity: 0.72,
  particleCount: 22,
  rings: 2,
  holographic: true,
  badgeLabel: '藏品检视',
};

/** 按 item code 注册的专属检视预设表, 方便后续为特定藏品定制动画 */
const customPresets = new Map<string, Partial<InspectPreset>>();

/**
 * 为指定 item code 注册专属检视动画预设
 */
export function registerInspectPreset(itemCode: string, preset: Partial<InspectPreset>): void {
  customPresets.set(itemCode, preset);
}

/**
 * 解析藏品的最终检视预设: 通用默认参数 + 品质颜色/炫彩特效 + 专属 item code 覆写
 */
export function resolveInspectPreset(
    item: InspectableCollectible,
    qualityOf: (level: number) => QualityStyle,
): InspectPreset {
  const q = qualityOf(item.quality);
  const override = item.code ? customPresets.get(item.code) : undefined;
  return {
    ...DEFAULT_PRESET,
    accentColor: q.color,
    rainbow: q.effect === QUALITY_EFFECT.rainbow,
    ...override,
  };
}

/**
 * 判断货仓开箱结算时是否应自动触发检视动画
 * 规则: 已注册专属预设, 或管理员在该品质上开启了 inspect_enabled
 */
export function shouldAutoInspect(
    qualityLevel: number,
    qualities: QualityStyle[],
    itemCode?: string,
): boolean {
  if (itemCode && customPresets.has(itemCode)) return true;
  const q = qualities.find((item) => item.level === qualityLevel);
  return !!q?.inspect_enabled;
}
