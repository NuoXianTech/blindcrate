'use client';

import {useRef, useState} from 'react';
import {ArrowDown, ArrowUp, ChevronDown, ChevronRight, ClipboardPaste, Copy, CopyPlus, FolderPlus, GripVertical, Plus, Trash2} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Textarea} from '@/components/ui/textarea';
import {check} from '@/hooks/use-submit';
import type {Condition, ConditionCatalog, ConditionGroup, GroupOp} from '@/lib/services/condition';
import {ConditionSimulation} from './ConditionSimulation';
import {Choice, ConditionFields, type FieldOptions} from './ConditionFields';
import {conditionCount, conditionText, counted, groups, newLeaf, validateCondition, type ConditionDraft} from './expression';
import {depth, move, nodeCount, replace} from './condition-tree';

interface EditorProps extends FieldOptions {
  draft: ConditionDraft;
  onChange: (draft: ConditionDraft) => void;
  empty: string;
}

function inspect(draft: ConditionDraft, catalog: ConditionCatalog) {
  try {
    return {node: validateCondition(draft, catalog), error: null};
  } catch (err) {
    return {node: null, error: err instanceof Error ? err.message : '条件格式错误'};
  }
}

export function readCondition(draft: ConditionDraft, catalog: ConditionCatalog, label: string): Condition {
  const result = inspect(draft, catalog);
  check(result.error && `${label} · ${result.error}`);
  return result.node!;
}

function Action({title, click, disabled, children}: {
  title: string; click: () => void; disabled?: boolean; children: React.ReactNode;
}) {
  return (
    <Button type="button" size="icon-xs" variant="ghost" title={title} aria-label={title} disabled={disabled} onClick={click}>
      {children}
    </Button>
  );
}

const shortcuts = [['stats.matches', '地图游玩次数'], ['stats.wins', '地图胜利次数']];
const pretty = (node: Condition) => JSON.stringify(node, null, 2);

export function ConditionEditor(props: EditorProps) {
  const {draft, catalog, disabled, onChange, empty} = props;
  const [closed, setClosed] = useState<Set<string>>(new Set());
  const drag = useRef<Condition | null>(null);
  const [clip, setClip] = useState<Condition | null>(null);
  const [backup, setBackup] = useState<Condition | null>(null);
  const {node: valid, error} = inspect(draft, catalog);
  const json = typeof draft === 'string';
  const count = valid && conditionCount(valid);
  const root = typeof draft === 'string' ? null : draft;

  const remaining = catalog.max_nodes - (root ? nodeCount(root) : 0);

  function edit(node: Condition, next: Condition | null, reset = false) {
    if (!root || disabled) return;
    if (reset) setClosed(new Set());
    onChange(replace(root, node, next));
  }

  function render(node: Condition, path: string, level: number, parent?: ConditionGroup, index = 0): React.ReactNode {
    const group = 'op' in node ? node : null;
    const collapsed = closed.has(path);
    const room = (g: ConditionGroup) => g.children.length < (g.op === 'not' ? 1 : catalog.max_children);
    const full = remaining < 1 || !group || !room(group) || level >= catalog.max_depth;
    const add = (child: Condition) => {
      if (group) edit(node, {...group, children: [...group.children, child]});
    };
    const reorder = (offset: number) => {
      if (!parent) return;
      const children = [...parent.children];
      children.splice(index, 1);
      children.splice(index + offset, 0, node);
      edit(parent, {...parent, children}, true);
    };
    const toggle = () => {
      const next = new Set(closed);
      if (collapsed) next.delete(path);
      else next.add(path);
      setClosed(next);
    };
    return (
      <div key={path} className={parent ? 'min-w-0 rounded-lg border bg-background p-2' : 'min-w-0'}
        onDragOver={(e) => {
          if (drag.current && !disabled) {
            e.stopPropagation(); e.preventDefault();
          }
        }}
        onDrop={(e) => {
          e.preventDefault();
          e.stopPropagation();
          const source = drag.current;
          drag.current = null;
          if (!root || !source || disabled || source === node) return;
          const target = group ?? parent;
          if (!target) return;
          const moved = move(root, source, target, group ? group.children.length : index);
          if (!moved || depth(moved) > catalog.max_depth || !room(target) && !target.children.includes(source)) {
            toast.error('目标组已满、移动后超出层数或目标在原组内');
            return;
          }
          onChange(moved);
          setClosed(new Set());
        }}>
        <div className="flex flex-wrap items-center gap-1">
          {parent && (
            <span draggable={!disabled} title="拖到目标组或条件行" className="cursor-grab text-muted-foreground"
              onDragStart={(e) => {
                drag.current = node; e.dataTransfer.setData('text/plain', path);
              }}
              onDragEnd={() => {
                drag.current = null;
              }}>
              <GripVertical className="size-4" />
            </span>
          )}
          <Action title={collapsed ? '展开' : '折叠'} click={toggle}>{collapsed ? <ChevronRight /> : <ChevronDown />}</Action>
          <span className="text-xs font-medium tabular-nums text-muted-foreground">{parent ? path : '规则'}</span>
          {group && !collapsed && (
            <>
              <div className="min-w-28">
                <Choice label="分组方式" labels={groups} value={group.op} disabled={disabled} change={(key) => {
                  const op = key as GroupOp;
                  edit(node, {op, children: group.children, ...(counted(op) && {count: group.count ?? 1})});
                }} />
              </div>
              {counted(group.op) && (
                <Input type="number" aria-label="满足数量" min={group.op === 'at_least' ? 1 : 0} max={group.children.length}
                  className="w-16" disabled={disabled} value={group.count ?? ''}
                  onChange={(e) => edit(node, {...group, count: e.target.value ? Number(e.target.value) : undefined})} />
              )}
              <span className="text-xs text-muted-foreground">{group.children.length} 项</span>
            </>
          )}
          <div className="ml-auto flex items-center text-muted-foreground">
            {parent && (
              <>
                <Action title="上移" disabled={disabled || !index} click={() => reorder(-1)}><ArrowUp /></Action>
                <Action title="下移" disabled={disabled || index === parent.children.length - 1} click={() => reorder(1)}><ArrowDown /></Action>
                <Action title="创建副本" disabled={disabled || !room(parent) || remaining < nodeCount(node)} click={() => {
                  const children = [...parent.children];
                  children.splice(index + 1, 0, structuredClone(node));
                  edit(parent, {...parent, children}, true);
                }}><CopyPlus /></Action>
              </>
            )}
            <Action title="复制条件" click={() => {
              setClip(node);
              toast.success('已复制，可在分组内粘贴');
            }}><Copy /></Action>
            <Action title="包入新组" disabled={disabled || remaining < 1 || level + depth(node) > catalog.max_depth}
              click={() => edit(node, {op: 'and', children: [node]}, true)}><FolderPlus /></Action>
            <Action title={parent ? '删除' : '清空规则'} disabled={disabled}
              click={() => edit(node, null, true)}><Trash2 /></Action>
          </div>
        </div>
        {collapsed ? <p className="mt-1 truncate text-xs text-muted-foreground">{conditionText(node, catalog)}</p> : group ? (
          <div className="mt-2 space-y-2 border-l-2 border-primary/25 pl-1.5 sm:pl-3">
            {group.children.map((child, i) => render(child, parent ? `${path}.${i + 1}` : String(i + 1), level + 1, group, i))}
            <div className="flex flex-wrap gap-1">
              <Button type="button" size="sm" variant="outline" disabled={disabled || full} onClick={() => add(newLeaf())}>
                <Plus />条件
              </Button>
              <Button type="button" size="sm" variant="ghost" disabled={disabled || full || remaining < 2 || level + 1 >= catalog.max_depth}
                onClick={() => add({op: 'and', children: [newLeaf()]})}><FolderPlus />分组</Button>
              {clip && <Button type="button" size="sm" variant="ghost" disabled={disabled || full || remaining < nodeCount(clip) || level + depth(clip) > catalog.max_depth}
                onClick={() => add(structuredClone(clip))}><ClipboardPaste />粘贴</Button>}
              {shortcuts.map(([key, label]) => {
                const f = catalog.facts.find((item) => item.key === key);
                return f && <Button key={key} type="button" size="sm" variant="link" disabled={disabled || full}
                  onClick={() => add(newLeaf(f))}>{label}</Button>;
              })}
            </div>
          </div>
        ) : 'fact' in node && (
          <div className="mt-2"><ConditionFields node={node} change={(next) => edit(node, next)} options={props} /></div>
        )}
      </div>
    );
  }

  return (
    <div className="min-w-0 space-y-3 rounded-xl border bg-muted/20 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex rounded-md bg-muted p-0.5">
          <Button type="button" size="xs" variant={json ? 'ghost' : 'secondary'} aria-pressed={!json} disabled={disabled || !valid}
            onClick={() => {
              if (valid) {
                setClosed(new Set()); onChange(valid);
              }
            }}>可视化</Button>
          <Button type="button" size="xs" variant={json ? 'secondary' : 'ghost'} aria-pressed={json} disabled={disabled}
            onClick={() => {
              if (root) {
                setBackup(root); onChange(pretty(root));
              }
            }}>JSON</Button>
        </div>
        <span className="text-xs text-muted-foreground">最多 {catalog.max_depth} 层 · 每组 {catalog.max_children} 项 · 上限 {catalog.max_nodes} 个节点</span>
      </div>
      {typeof draft === 'string' ? (
        <>
          <Textarea aria-label="条件 JSON" spellCheck={false} className="min-h-56 max-h-96 font-mono text-xs" value={draft}
            disabled={disabled} onChange={(e) => onChange(e.target.value)} />
          <div className="flex gap-2">
            <Button type="button" size="xs" variant="outline" disabled={disabled || !valid}
              onClick={() => valid && onChange(pretty(valid))}>格式化</Button>
            {backup && <Button type="button" size="xs" variant="ghost" disabled={disabled}
              onClick={() => onChange(backup)}>撤销 JSON 编辑</Button>}
          </div>
        </>
      ) : render(draft, '', 1)}
      <div aria-live="polite" className="border-t pt-2 text-xs leading-relaxed wrap-anywhere">
        {error ? <p className="text-destructive">{error}</p> :
          <p><span className="mr-2 font-medium text-muted-foreground">预览 · {count} 条</span>{valid && count ? conditionText(valid, catalog) : empty}</p>}
      </div>
      {valid && catalog.scene && (
        <ConditionSimulation key={JSON.stringify(valid)} node={valid} catalog={catalog} disabled={disabled} />
      )}
    </div>
  );
}
