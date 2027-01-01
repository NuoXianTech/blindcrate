'use client';

import {useId} from 'react';
import {ResourceSelect} from '@/components/form/ResourceSelect';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import type {ConditionCatalog, ConditionLeaf, ConditionValue} from '@/lib/services/condition';
import type {AdminItem} from '@/lib/services/item';
import type {Currency} from '@/lib/services/wallet';
import {fromLocalInput, toLocalInput} from '@/lib/utils';
import {integerInput, multiple, newLeaf, numeric, operators} from './expression';
import {ParamField} from './ParamField';

export interface FieldOptions {
  catalog: ConditionCatalog;
  items: AdminItem[];
  currencies: Currency[];
  disabled?: boolean;
}

export function Choice({label, value, labels, disabled, change}: {
  label: string;
  value: string;
  labels: Record<string, string>;
  disabled?: boolean;
  change: (value: string) => void;
}) {
  return (
    <Select value={value} disabled={disabled} onValueChange={change}>
      <SelectTrigger aria-label={label} className="w-full"><SelectValue /></SelectTrigger>
      <SelectContent>
        {Object.entries(labels).map(([key, text]) => <SelectItem key={key} value={key}>{text}</SelectItem>)}
      </SelectContent>
    </Select>
  );
}

export function ConditionFields({node, change, options}: {
  node: ConditionLeaf;
  change: (next: ConditionLeaf) => void;
  options: FieldOptions;
}) {
  const id = useId();
  const {catalog, disabled} = options;
  const fact = catalog.facts.find((f) => f.key === node.fact);
  const {operator, value} = node;
  const choices = fact?.choices?.map((v) => ({value: v, label: v}));
  const list = multiple(operator);
  const values = [value].flat().map(String);
  const update = (v: ConditionValue) => change({...node, value: v});
  const unit = node.fact === 'stats.win_rate' ? '基点，6000 表示 60%' : fact?.kind === 'money' ? '货币最小单位' : '';
  return (
    <div className="grid min-w-0 gap-3">
      <ResourceSelect options={catalog.facts.map((f) => ({value: f.key, label: f.label, hint: f.category}))}
        value={node.fact} placeholder="搜索条件名称、分类或代码" disabled={disabled}
        onChange={(key) => {
          if (key !== node.fact) change(newLeaf(catalog.facts.find((f) => f.key === key)));
        }} />
      {fact && (
        <>
          {fact.description && <p className="text-xs text-muted-foreground">{fact.description}</p>}
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,9rem),1fr))] items-start gap-3 [&>*]:min-w-0">
            {fact.fields.map((field) => {
              const v = node.params?.[field.key] ?? (field.required ? '' : field.default ?? '');
              const date = field.input === 'datetime';
              const input = Array.isArray(v) ? v.map(String) : typeof v === 'boolean' ? v :
                date && v ? toLocalInput(String(v)) : String(v);
              return (
                <ParamField key={field.key} id={`${id}-${field.key}`} field={field} value={input}
                  items={options.items} currencies={options.currencies} disabled={disabled}
                  onChange={(next) => {
                    const params = {...node.params};
                    if (next === '' || Array.isArray(next) && !next.length) delete params[field.key];
                    else if (Array.isArray(next)) params[field.key] = next.map((x) => field.type === 'int_list' ? integerInput(String(x)) : String(x));
                    else if (typeof next === 'boolean') params[field.key] = next;
                    else if (date) params[field.key] = fromLocalInput(next) ?? next;
                    else params[field.key] = field.type === 'int' ? integerInput(next) : next;
                    change({...node, params});
                  }} />
              );
            })}
          </div>
          <div className="flex flex-wrap items-start gap-2">
            <div className="min-w-24">
              <Choice label="比较方式" value={operator} disabled={disabled}
                labels={Object.fromEntries(fact.operators.map((op) => [op, operators[op] ?? op]))}
                change={(op) => change({...node, operator: op, value: multiple(op) === list &&
                  (op === 'between') === (operator === 'between') ? value : newLeaf(fact, op).value})} />
            </div>
            <div className="min-w-[min(100%,8rem)] flex-1 space-y-1">
              {fact.kind === 'boolean' ? (
                <Choice label="目标值" value={String(value)} labels={{true: '是', false: '否'}} disabled={disabled}
                  change={(v) => update(v === 'true')} />
              ) : choices && list ? (
                <ParamField id={id} field={{key: 'value', label: '目标值', input: 'multiselect', type: 'string_list',
                  help: '', required: true, options: choices}} value={values} items={options.items} currencies={options.currencies}
                disabled={disabled} onChange={(v) => {
                  if (Array.isArray(v)) update(v.map(String));
                }} />
              ) : choices ? (
                <Choice label="目标值" value={String(value)} labels={Object.fromEntries(choices.map((o) => [o.value, o.label]))}
                  disabled={disabled} change={update} />
              ) : list ? (
                <textarea className="w-full rounded-md border bg-transparent p-2 text-sm" aria-label="目标值，每行一个"
                  placeholder="每行一个值" disabled={disabled} value={values.join('\n')} onChange={(e) => update(e.target.value.split('\n'))} />
              ) : (
                <div className="flex flex-wrap gap-1">
                  {values.map((v, i) => {
                    const label = operator === 'between' ? (i ? '上限' : '下限') : '目标值';
                    return (
                      <Input key={i} aria-label={label} placeholder={label} className="min-w-24 flex-1"
                        value={v} disabled={disabled} onChange={(e) => {
                          const text = e.target.value;
                          const parsed = numeric(fact) ? integerInput(text) : text;
                          update(operator === 'between' ? values.map((x, j) => j === i ? parsed : numeric(fact) ? integerInput(x) : x) : parsed);
                        }} />
                    );
                  })}
                </div>
              )}
              {unit && <p className="text-xs text-muted-foreground">{unit}</p>}
            </div>
          </div>
        </>
      )}
    </div>
  );
}
