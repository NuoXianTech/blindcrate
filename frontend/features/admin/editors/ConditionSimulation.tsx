'use client';

import {useState} from 'react';
import {FlaskConical, LoaderCircle} from 'lucide-react';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {ConditionProgress} from '@/features/condition/ConditionProgress';
import type {Condition, ConditionCatalog, ConditionFact, ConditionLeaf, ConditionReport, ConditionValue} from '@/lib/services/condition';
import {ConditionAdminService} from '@/lib/services/condition/admin';
import {toErrorMessage} from '@/lib/services/core';
import {Choice} from './ConditionFields';
import {conditionText, integerInput, numeric} from './expression';

interface Sample {
  fact: ConditionFact;
  leaf: ConditionLeaf;
  paths: string[];
  initial: string;
}

// 与后端事实缓存相同，比较方式和目标值不影响当前值。
function samples(root: Condition, catalog: ConditionCatalog): Sample[] {
  const rows = new Map<string, Sample>();
  function visit(node: Condition, path: string) {
    if ('op' in node) {
      node.children.forEach((c, i) => visit(c, `${path}/children/${i}`));
      return;
    }
    const params = Object.entries(node.params ?? {}).sort(([a], [b]) => a.localeCompare(b));
    const key = JSON.stringify([node.fact, params]);
    const existing = rows.get(key);
    if (existing) {
      existing.paths.push(path);
      return;
    }
    const fact = catalog.facts.find((f) => f.key === node.fact)!;
    const initial = numeric(fact) ? '0' : fact.kind === 'boolean' ? 'false' : fact.choices?.[0] ?? '';
    rows.set(key, {fact, leaf: node, paths: [path], initial});
  }
  visit(root, '');
  return [...rows.values()];
}

function sampleValue(fact: ConditionFact, value: string): ConditionValue {
  if (numeric(fact)) return integerInput(value);
  if (fact.kind === 'boolean') return value === 'true';
  if (fact.kind === 'set') return value.split('\n').filter(Boolean);
  return value;
}

function Trace({report, manual}: {report: ConditionReport; manual: boolean}) {
  return (
    <div className="space-y-2 border-t pt-3">
      <p role="status" className="text-sm font-medium">{report.result.met ? '满足条件' : '未满足条件'}</p>
      <ConditionProgress result={report.result} empty="无条件限制" />
      <details className="text-xs text-muted-foreground">
        <summary className="cursor-pointer">执行明细 · {report.entries.length} 个节点</summary>
        <ol className="mt-2 max-h-48 space-y-1 overflow-auto font-mono">
          {report.entries.map((entry) => (
            <li key={entry.path} className="flex flex-wrap justify-between gap-1 wrap-anywhere">
              <span>{entry.path || '根节点'}</span>
              <span>{entry.cached ? (manual ? '模拟值' : '复用当前值') :
                entry.reads?.map((r) => r.source + (r.cached ? '（缓存）' : '')).join('、')}</span>
              <span>{(entry.elapsed_ns / 1000).toFixed(1)} μs</span>
            </li>
          ))}
        </ol>
      </details>
    </div>
  );
}

export function ConditionSimulation({node, catalog, disabled}: {node: Condition; catalog: ConditionCatalog; disabled?: boolean}) {
  const [open, setOpen] = useState(false);
  const [manual, setManual] = useState(true);
  const [id, setID] = useState('');
  const [inputs, setInputs] = useState<Record<string, string>>({});
  const [pending, setPending] = useState(false);
  const [report, setReport] = useState<ConditionReport>();
  const [error, setError] = useState('');
  const rows = open && manual ? samples(node, catalog) : [];
  const busy = disabled || pending;
  const canRun = !busy && (manual || /^[1-9]\d{0,18}$/.test(id.trim()));
  const reset = () => {
    setReport(undefined);
    setError('');
  };
  async function run() {
    if (!canRun || !catalog.scene) return;
    reset();
    setPending(true);
    try {
      const values: Record<string, ConditionValue> = {};
      for (const row of rows) {
        const v = sampleValue(row.fact, inputs[row.paths[0]] ?? row.initial);
        for (const path of row.paths) values[path] = v;
      }
      setReport(await ConditionAdminService.simulate(catalog.scene, node, manual ? {values} : {user_id: id.trim()}));
    } catch (e) {
      setError(toErrorMessage(e));
    } finally {
      setPending(false);
    }
  }
  return (
    <div className="space-y-2 border-t pt-2">
      <Button variant="ghost" size="sm" type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
        <FlaskConical />{open ? '收起模拟' : '模拟检查'}
      </Button>
      {open && (
        <div className="space-y-3 rounded-lg border bg-background p-3" onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing && e.target instanceof HTMLInputElement) {
            e.preventDefault();
            void run();
          }
        }}>
          <div className="flex flex-wrap gap-1">
            {['手填当前值', '指定玩家'].map((text, i) => (
              <Button key={text} type="button" size="xs" disabled={busy} aria-pressed={manual === !i}
                variant={manual === !i ? 'default' : 'outline'} onClick={() => {
                  reset(); setManual(!i);
                }}>{text}</Button>
            ))}
          </div>
          <p className="text-xs text-muted-foreground">{manual ? '只使用下方模拟值。相同条件和参数共用一个当前值。' :
            '读取该玩家此刻的数据，仅检查草稿，不保存或发放奖励。'}</p>
          {manual ? rows.map(({fact, leaf, paths, initial}) => {
            const key = paths[0];
            const value = inputs[key] ?? initial;
            const label = conditionText(leaf, catalog);
            const change = (v: string) => {
              reset(); setInputs({...inputs, [key]: v});
            };
            return (
              <div key={key} className="grid min-w-0 gap-1.5">
                <span className="text-xs wrap-anywhere">{label}{paths.length > 1 && `（共用 ${paths.length} 项）`}</span>
                {fact.kind === 'boolean' || fact.choices?.length ? (
                  <Choice label={label} value={value} disabled={busy} change={change}
                    labels={fact.kind === 'boolean' ? {true: '是', false: '否'} : Object.fromEntries((fact.choices ?? []).map((v) => [v, v]))} />
                ) : fact.kind === 'set' ? (
                  <textarea className="rounded-md border p-2 text-sm" aria-label={label} placeholder="每行一个值" disabled={busy}
                    value={value} onChange={(e) => change(e.target.value)} />
                ) : (
                  <Input aria-label={label} value={value} disabled={busy} onChange={(e) => change(e.target.value)}
                    placeholder={fact.kind === 'timestamp' ? 'RFC3339 带时区时间' : '当前值'} />
                )}
              </div>
            );
          }) : (
            <Input inputMode="numeric" aria-label="玩家 ID" placeholder="玩家 ID" disabled={busy}
              value={id} onChange={(e) => {
                reset(); setID(e.target.value);
              }} />
          )}
          <Button type="button" size="sm" disabled={!canRun} onClick={run}>
            {pending && <LoaderCircle className="animate-spin" />}运行检查
          </Button>
          {error && <p role="alert" className="text-sm text-destructive wrap-anywhere">{error}</p>}
          {report && <Trace report={report} manual={manual} />}
        </div>
      )}
    </div>
  );
}
