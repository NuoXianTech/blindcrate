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

'use client';

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {createPortal} from 'react-dom';
import {ChevronRight, FastForward, RotateCcw, X} from 'lucide-react';
import {AnimatePresence, motion, useMotionTemplate, useMotionValue, useReducedMotion, useSpring, useTransform} from 'motion/react';
import {cn} from 'cn';
import {Button} from '@/components/ui/button';
import {ItemImage} from '@/components/common/item';
import {useQualities} from '@/components/common/site';
import {CurrencyIcon} from '@/components/common/wallet';
import {formatAmount} from '@/lib/utils';
import {resolveInspectPreset} from './registry';
import type {InspectPreset, InspectableCollectible} from './types';

interface CollectibleInspectModalProps {
  /** 待检视的藏品队列, 空数组时关闭 */
  items: InspectableCollectible[];
  /** 关闭或全部跳过回调 */
  onClose: () => void;
}

/** 确定性粒子参数, 避免渲染期调用 Math.random */
interface ParticleSpec {
  id: number;
  angle: number;
  radius: number;
  size: number;
  delay: number;
  duration: number;
}

function buildParticles(count: number): ParticleSpec[] {
  const list: ParticleSpec[] = [];
  for (let i = 0; i < count; i++) {
    const t = (i + 1) / (count + 1);
    const angle = ((i * 137.508) % 360) * (Math.PI / 180);
    const radius = 110 + ((i * 47) % 140);
    const size = 2.5 + ((i * 13) % 4);
    list.push({
      id: i,
      angle,
      radius,
      size,
      delay: (t * 0.45) % 0.6,
      duration: 2.2 + ((i * 19) % 18) / 10,
    });
  }
  return list;
}

/** 估值滚动数字 */
function RollingValue({value, decimals, active}: { value: number; decimals: number; active: boolean }) {
  const [display, setDisplay] = useState(0);

  useEffect(() => {
    if (!active) return;
    let raf = 0;
    const duration = 900;
    const start = performance.now();
    const tick = (now: number) => {
      const progress = Math.min(1, (now - start) / duration);
      // easeOutExpo
      const eased = progress === 1 ? 1 : 1 - Math.pow(2, -10 * progress);
      setDisplay(Math.round(value * eased));
      if (progress < 1) {
        raf = requestAnimationFrame(tick);
      }
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [value, active]);

  return <>{formatAmount(active ? display : value, decimals)}</>;
}

/** 单件藏品的电影级入场 + 3D 交互检视舞台 */
function InspectStage({
  item,
  preset,
  qualityName,
  qualityTextClass,
  index,
  total,
  reduced,
  onNext,
  onSkipAll,
}: {
  item: InspectableCollectible;
  preset: InspectPreset;
  qualityName: string;
  qualityTextClass: string;
  index: number;
  total: number;
  reduced: boolean;
  onNext: () => void;
  onSkipAll: () => void;
}) {
  const [phase, setPhase] = useState<'intro' | 'inspect'>(reduced ? 'inspect' : 'intro');
  const [replaySeed, setReplaySeed] = useState(0);
  const [dragging, setDragging] = useState(false);
  const cardRef = useRef<HTMLDivElement>(null);

  const particles = useMemo(() => buildParticles(preset.particleCount), [preset.particleCount]);

  // 入场过场自动过渡到 3D 检视态
  useEffect(() => {
    if (reduced || phase !== 'intro') return;
    const timer = window.setTimeout(() => setPhase('inspect'), preset.introMs);
    return () => window.clearTimeout(timer);
  }, [phase, preset.introMs, reduced, replaySeed]);

  // 3D 倾斜运动值
  const pointerX = useMotionValue(0);
  const pointerY = useMotionValue(0);
  const springConfig = {stiffness: 220, damping: 24, mass: 0.6};
  const smoothX = useSpring(pointerX, springConfig);
  const smoothY = useSpring(pointerY, springConfig);

  const rotateY = useTransform(smoothX, [-1, 1], [-24, 24]);
  const rotateX = useTransform(smoothY, [-1, 1], [20, -20]);
  const glareX = useTransform(smoothX, [-1, 1], [15, 85]);
  const glareY = useTransform(smoothY, [-1, 1], [15, 85]);
  const glareBg = useMotionTemplate`radial-gradient(circle at ${glareX}% ${glareY}%, rgba(255,255,255,0.42) 0%, rgba(255,255,255,0.12) 28%, transparent 65%)`;

  const updatePointer = useCallback((clientX: number, clientY: number, boost = 1) => {
    const el = cardRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const nx = ((clientX - rect.left) / rect.width) * 2 - 1;
    const ny = ((clientY - rect.top) / rect.height) * 2 - 1;
    pointerX.set(Math.max(-1.25, Math.min(1.25, nx * boost)));
    pointerY.set(Math.max(-1.25, Math.min(1.25, ny * boost)));
  }, [pointerX, pointerY]);

  const resetPointer = useCallback(() => {
    setDragging(false);
    pointerX.set(0);
    pointerY.set(0);
  }, [pointerX, pointerY]);

  const handleReplay = useCallback(() => {
    resetPointer();
    setReplaySeed((s) => s + 1);
    setPhase(reduced ? 'inspect' : 'intro');
  }, [reduced, resetPointer]);

  const hasNext = index + 1 < total;

  // 键盘快捷键: Space/Enter 跳过过场或进入下一件, Esc 关闭全部 (捕获阶段阻止误关底层 Dialog)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onSkipAll();
      } else if (e.key === ' ' || e.key === 'Enter') {
        e.preventDefault();
        e.stopPropagation();
        if (phase === 'intro') {
          setPhase('inspect');
        } else {
          onNext();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [phase, onNext, onSkipAll]);

  const accent = preset.accentColor;
  const rainbowColors = ['#f59e0b', '#ec4899', '#8b5cf6', '#38bdf8', '#10b981'];
  const stageBg = preset.rainbow ?
    'radial-gradient(circle at 50% 44%, rgba(255,255,255,0.12) 0%, rgba(139,92,246,0.08) 26%, rgba(5, 7, 12, 0.95) 68%)' :
    `radial-gradient(circle at 50% 44%, ${accent}24 0%, ${accent}0c 26%, rgba(5, 7, 12, 0.95) 68%)`;
  const beamBg = preset.rainbow ?
    'linear-gradient(180deg, rgba(255,255,255,0) 0%, rgba(168,85,247,0.34) 32%, rgba(56,189,248,0.24) 64%, rgba(255,255,255,0) 100%)' :
    `linear-gradient(180deg, ${accent}00 0%, ${accent}48 38%, ${accent}1a 72%, ${accent}00 100%)`;

  return (
    <div
      key={replaySeed}
      className="relative flex size-full flex-col items-center justify-between overflow-hidden px-4 py-6 select-none sm:px-8 sm:py-8"
      onClick={() => {
        if (phase === 'intro') setPhase('inspect');
      }}
    >
      {/* 背景径向聚光与品质氛围 */}
      <div
        className="pointer-events-none absolute inset-0"
        style={{background: stageBg}}
      />

      {/* 垂直电影光柱 */}
      {!reduced && (
        <motion.div
          className="pointer-events-none absolute inset-y-0 left-1/2 -translate-x-1/2"
          style={{
            width: 240,
            background: beamBg,
            filter: 'blur(28px)',
          }}
          initial={{opacity: 0, scaleX: 0.2}}
          animate={{
            opacity: phase === 'intro' ? preset.beamIntensity : preset.beamIntensity * 0.45,
            scaleX: phase === 'intro' ? [0.2, 1.35, 1] : 1,
          }}
          transition={{duration: 0.9, ease: [0.16, 1, 0.3, 1]}}
        />
      )}

      {/* 顶部控制栏 */}
      <div className="relative z-20 flex w-full max-w-3xl items-center justify-between gap-3">
        <div className="flex items-center gap-2 text-xs text-white/75">
          {total > 1 && (
            <span className="rounded-full border border-white/15 bg-white/10 px-2.5 py-0.5 font-mono text-[11px] tabular-nums text-white">
              {index + 1} / {total}
            </span>
          )}
        </div>

        <div className="flex items-center gap-2" onClick={(e) => e.stopPropagation()}>
          {!reduced && phase === 'inspect' && (
            <Button
              size="sm"
              variant="ghost"
              className="h-8 text-xs text-white/75 hover:bg-white/10 hover:text-white"
              onClick={handleReplay}
            >
              <RotateCcw className="size-3.5" />
              重播
            </Button>
          )}
          {total > 1 && (
            <Button
              size="sm"
              variant="ghost"
              className="h-8 text-xs text-white/75 hover:bg-white/10 hover:text-white"
              onClick={onSkipAll}
            >
              <FastForward className="size-3.5" />
              全部跳过
            </Button>
          )}
          <Button
            size="icon"
            variant="ghost"
            className="size-8 text-white/75 hover:bg-white/10 hover:text-white"
            onClick={onSkipAll}
            aria-label="关闭检视"
          >
            <X className="size-4" />
          </Button>
        </div>
      </div>

      {/* 中央 3D 检视舞台 */}
      <div className="relative z-10 flex flex-1 flex-col items-center justify-center">
        {/* 爆发冲击波光环 */}
        {!reduced && Array.from({length: preset.rings}, (_, i) => {
          const ringColor = preset.rainbow ? rainbowColors[i % rainbowColors.length] : accent;
          return (
            <motion.div
              key={i}
              className="pointer-events-none absolute rounded-full border"
              style={{
                width: 240 + i * 56,
                height: 240 + i * 56,
                borderColor: `${ringColor}88`,
                boxShadow: `0 0 24px ${ringColor}44`,
              }}
              initial={{scale: 0.25, opacity: 0.95}}
              animate={{scale: 1.55 + i * 0.22, opacity: 0}}
              transition={{
                duration: 1.05 + i * 0.22,
                delay: i * 0.14,
                ease: [0.16, 1, 0.3, 1],
              }}
            />
          );
        })}

        {/* 品质粒子 */}
        {!reduced && particles.map((p) => {
          const tx = Math.cos(p.angle) * p.radius;
          const ty = Math.sin(p.angle) * p.radius;
          const particleColor = preset.rainbow ? rainbowColors[p.id % rainbowColors.length] : accent;
          return (
            <motion.span
              key={p.id}
              className="pointer-events-none absolute rounded-full"
              style={{
                width: p.size,
                height: p.size,
                backgroundColor: particleColor,
                boxShadow: `0 0 10px ${particleColor}`,
              }}
              initial={{x: 0, y: 0, opacity: 0, scale: 0}}
              animate={{
                x: [0, tx * 0.85, tx],
                y: [0, ty * 0.85, ty - 18],
                opacity: [0, 0.95, 0],
                scale: [0.4, 1.15, 0.3],
              }}
              transition={{
                duration: p.duration,
                delay: p.delay,
                repeat: Infinity,
                repeatDelay: 0.5,
                ease: 'easeOut',
              }}
            />
          );
        })}

        {/* 3D 透视容器 */}
        <div
          style={{perspective: 1100}}
          className="relative flex items-center justify-center"
          onClick={(e) => {
            if (phase === 'inspect') e.stopPropagation();
          }}
        >
          <motion.div
            ref={cardRef}
            className={cn(
                'relative flex size-60 flex-col items-center justify-center overflow-hidden rounded-2xl border bg-zinc-950/90 p-6 shadow-2xl sm:size-72',
                phase === 'inspect' && (dragging ? 'cursor-grabbing' : 'cursor-grab'),
            )}
            style={{
              rotateX: reduced || phase === 'intro' ? 0 : rotateX,
              rotateY: reduced || phase === 'intro' ? 0 : rotateY,
              transformStyle: 'preserve-3d',
              borderColor: preset.rainbow ? 'rgba(255,255,255,0.32)' : `${accent}88`,
              boxShadow: preset.rainbow ?
                '0 25px 60px -15px rgba(0,0,0,0.85), 0 0 42px rgba(168,85,247,0.28)' :
                `0 25px 60px -15px rgba(0,0,0,0.85), 0 0 42px ${accent}40`,
            }}
            initial={reduced ? {opacity: 0} : {opacity: 0, scale: 0.35, y: 36, rotateZ: -6}}
            animate={
              reduced ?
                {opacity: 1} :
                phase === 'intro' ?
                  {opacity: 1, scale: [0.35, 1.08, 1], y: [36, -6, 0], rotateZ: [-6, 1.5, 0]} :
                  {opacity: 1, scale: 1, y: [0, -6, 0], rotateZ: 0}
            }
            transition={
              phase === 'intro' ?
                {duration: 0.9, ease: [0.16, 1, 0.3, 1]} :
                {y: {duration: 3.4, repeat: Infinity, ease: 'easeInOut'}}
            }
            onPointerMove={(e) => {
              if (phase !== 'inspect' || reduced) return;
              updatePointer(e.clientX, e.clientY, dragging ? 1.25 : 0.85);
            }}
            onPointerDown={(e) => {
              if (phase !== 'inspect' || reduced) return;
              setDragging(true);
              e.currentTarget.setPointerCapture(e.pointerId);
              updatePointer(e.clientX, e.clientY, 1.25);
            }}
            onPointerUp={resetPointer}
            onPointerCancel={resetPointer}
            onPointerLeave={() => {
              if (!dragging) resetPointer();
            }}
          >
            {/* 炫彩品质流光内边框 */}
            {preset.rainbow && (
              <span className="pointer-events-none absolute inset-0 rounded-2xl ring-2 ring-white/25 ring-inset" />
            )}

            {/* 内部径向背光 */}
            <div
              className="pointer-events-none absolute inset-4 rounded-xl opacity-50"
              style={{
                background: preset.rainbow ?
                  'radial-gradient(circle, rgba(255,255,255,0.22) 0%, transparent 72%)' :
                  `radial-gradient(circle, ${accent}44 0%, transparent 72%)`,
              }}
            />

            {/* 藏品主体图像 (3D 浮起层级) */}
            <div
              className="relative flex size-full items-center justify-center p-2"
              style={{transform: 'translateZ(36px)'}}
            >
              <ItemImage
                item={item}
                className="size-full drop-shadow-[0_14px_24px_rgba(0,0,0,0.75)]"
              />
            </div>

            {/* 3D 动态全息/金属高光反射 */}
            {preset.holographic && !reduced && (
              <motion.div
                className="pointer-events-none absolute inset-0 mix-blend-screen"
                style={{background: glareBg}}
              />
            )}

            {/* 入场斜向扫光 */}
            {!reduced && (
              <motion.div
                className="pointer-events-none absolute -inset-y-8 w-24 -skew-x-20 bg-gradient-to-r from-transparent via-white/45 to-transparent"
                initial={{left: '-40%', opacity: 0}}
                animate={{left: '140%', opacity: [0, 1, 0]}}
                transition={{duration: 0.95, delay: 0.35, ease: 'easeInOut'}}
              />
            )}
          </motion.div>
        </div>

        {/* 底座投影光晕 */}
        <motion.div
          className="pointer-events-none mt-5 h-4 w-48 rounded-full blur-md sm:w-56"
          style={{
            background: preset.rainbow ?
              'radial-gradient(ellipse at center, rgba(255,255,255,0.42) 0%, transparent 72%)' :
              `radial-gradient(ellipse at center, ${accent}88 0%, transparent 72%)`,
          }}
          animate={reduced ? undefined : {scaleX: [0.92, 1.06, 0.92], opacity: [0.55, 0.9, 0.55]}}
          transition={{duration: 3.4, repeat: Infinity, ease: 'easeInOut'}}
        />
      </div>

      {/* 底部拍卖行鉴定铭牌与操作栏 */}
      <motion.div
        className="relative z-20 flex w-full max-w-xl flex-col items-center gap-3 text-center"
        initial={reduced ? false : {opacity: 0, y: 18}}
        animate={{opacity: 1, y: 0}}
        transition={{duration: 0.45, delay: reduced ? 0 : 0.35}}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex flex-wrap items-center justify-center gap-2">
          <span
            className="rounded-full border px-2.5 py-0.5 text-xs font-medium"
            style={
              preset.rainbow ?
                {borderColor: 'rgba(255,255,255,0.25)', backgroundColor: 'rgba(255,255,255,0.08)'} :
                {borderColor: `${accent}66`, backgroundColor: `${accent}20`}
            }
          >
            <span className={qualityTextClass}>{qualityName}品质</span>
          </span>
          {item.width && item.height && (
            <span className="rounded-full border border-white/15 bg-white/5 px-2.5 py-0.5 font-mono text-xs text-white/70">
              {item.width}×{item.height} 格
            </span>
          )}
        </div>

        <h2 className={cn('text-2xl font-bold tracking-tight sm:text-3xl', qualityTextClass)}>
          {item.name}
        </h2>

        {item.sell_price !== undefined && item.sell_price > 0 && (
          <div className="flex items-center gap-1.5 rounded-full border border-white/15 bg-white/5 px-4 py-1.5 text-base font-bold text-white">
            {item.currency && <CurrencyIcon currency={item.currency} className="size-4" />}
            <span className="font-mono tabular-nums">
              <RollingValue value={item.sell_price} decimals={item.decimals ?? 0} active={!reduced} />
            </span>
          </div>
        )}

        {item.description && (
          <p className="line-clamp-2 max-w-md text-xs text-white/65 sm:text-sm">{item.description}</p>
        )}

        <div className="mt-2 flex items-center gap-3">
          {phase === 'intro' ? (
            <Button
              size="sm"
              variant="secondary"
              className="min-w-28"
              onClick={() => setPhase('inspect')}
            >
              跳过过场
            </Button>
          ) : (
            <Button size="sm" className="min-w-32" onClick={onNext}>
              {hasNext ? (
                <>
                  下一件藏品
                  <ChevronRight className="size-4" />
                </>
              ) : (
                '完成检视'
              )}
            </Button>
          )}
        </div>

        <p className="text-[11px] text-white/45">
          {phase === 'intro' ? '点击任意处或按空格跳过过场' : '移动或拖拽卡片可 3D 检视 · 按空格继续 · ESC 关闭'}
        </p>
      </motion.div>
    </div>
  );
}

/**
 * 藏品检视全屏弹窗: 支持单件重看与货仓多件高价值藏品队列依次播放
 */
export function CollectibleInspectModal({items, onClose}: CollectibleInspectModalProps) {
  const reduced = !!useReducedMotion();
  const {qualityOf} = useQualities();
  const [index, setIndex] = useState(0);

  // 队列变化时重置索引
  const [prevItems, setPrevItems] = useState(items);
  if (prevItems !== items) {
    setPrevItems(items);
    setIndex(0);
  }

  const current = items[index];
  const open = items.length > 0 && !!current;

  const handleNext = useCallback(() => {
    if (index + 1 < items.length) {
      setIndex((i) => i + 1);
    } else {
      onClose();
    }
  }, [index, items.length, onClose]);

  if (typeof document === 'undefined') return null;

  return createPortal(
      <AnimatePresence>
        {open && current && (() => {
          const q = qualityOf(current.quality);
          const preset = resolveInspectPreset(current, qualityOf);
          return (
            <motion.div
              key="collectible-inspect-backdrop"
              className="fixed inset-0 z-50 bg-black/92 backdrop-blur-md"
              initial={{opacity: 0}}
              animate={{opacity: 1}}
              exit={{opacity: 0}}
              transition={{duration: 0.25}}
              role="dialog"
              aria-modal="true"
              aria-label={`检视藏品: ${current.name}`}
            >
              <InspectStage
                key={`${index}:${current.code ?? current.name}`}
                item={current}
                preset={preset}
                qualityName={q.name}
                qualityTextClass={q.text}
                index={index}
                total={items.length}
                reduced={reduced}
                onNext={handleNext}
                onSkipAll={onClose}
              />
            </motion.div>
          );
        })()}
      </AnimatePresence>,
      document.body,
  );
}
