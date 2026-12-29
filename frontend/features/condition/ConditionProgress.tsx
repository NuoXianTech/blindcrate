import {CheckCircle2, ChevronRight, CircleDashed} from 'lucide-react';
import {cn} from 'cn';
import type {ConditionResult, ConditionValue} from '@/lib/services/condition';

function display(value: ConditionValue, fact: string) {
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (Array.isArray(value)) return value.join('、') || '空集';
  if (fact === 'stats.win_rate' && typeof value === 'number') return `${value / 100}%`;
  return String(value) || '空';
}

function Status({met}: {met: boolean}) {
  const Icon = met ? CheckCircle2 : CircleDashed;
  return (
    <span className="inline-flex shrink-0 items-center gap-1">
      <Icon className="size-3.5" aria-hidden />
      <span className="sr-only">{met ? '已满足' : '未满足'}</span>
    </span>
  );
}

function Branch({node, optional = false}: {node: ConditionResult; optional?: boolean}) {
  const color = node.met ? 'text-quality-green' : optional ? 'text-muted-foreground' : 'text-destructive';
  if ('op' in node) {
    return (
      <details open={node.path === '' || !optional && !node.met} className="min-w-0 [&[open]>summary>svg]:rotate-90">
        <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded py-0.5 [&::-webkit-details-marker]:hidden">
          <ChevronRight className="size-3 shrink-0 text-muted-foreground transition-transform" />
          <span className={cn('flex items-center gap-1 font-medium', color)}>
            <Status met={node.met} />{node.text}
          </span>
          <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">命中 {node.matched}/{node.total}</span>
        </summary>
        <ul className="ml-1.5 space-y-1 border-l pl-2">
          {node.children.map((child) => (
            <li key={child.path}><Branch node={child} optional={optional || node.met} /></li>
          ))}
        </ul>
      </details>
    );
  }
  const {current, value} = node;
  const ratio = node.operator === 'gte' && typeof current === 'number' && typeof value === 'number' &&
    current >= 0 && value > 0 ? Math.min(current / value, 1) : null;
  return (
    <div className="min-w-0 space-y-1 py-0.5">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
        <span className={cn('inline-flex min-w-0 items-center gap-1.5 wrap-anywhere', color)}>
          <Status met={node.met} />{node.text}
        </span>
        {current !== undefined && current !== null && (
          <span className="ml-auto text-xs text-muted-foreground tabular-nums wrap-anywhere">当前 {display(current, node.fact)}</span>
        )}
      </div>
      {ratio !== null && !node.met && !optional && (
        <div className="h-1 overflow-hidden rounded-full bg-muted" aria-hidden>
          <div className="h-full rounded-full bg-primary" style={{width: `${ratio * 100}%`}} />
        </div>
      )}
    </div>
  );
}

export function ConditionProgress({result, empty}: {result: ConditionResult; empty?: string}) {
  if ('op' in result && !result.total) return empty ? <span className="text-muted-foreground">{empty}</span> : null;
  return <div className="min-w-0 text-sm"><Branch node={result} /></div>;
}
