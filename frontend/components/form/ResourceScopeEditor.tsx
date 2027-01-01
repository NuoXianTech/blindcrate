'use client';

import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {MAX_SCOPE_VALUES, type ScopeDraft} from '@/lib/services/options/scope';
import {ResourceSelect} from './ResourceSelect';
import type {ResourceSource} from './use-resource-options';

type Props = ResourceSource & {
  id: string;
  label: string;
  noun?: string;
  value: ScopeDraft;
  onChange: (value: ScopeDraft) => void;
  disabled?: boolean;
};

export function ResourceScopeEditor({id, label, noun = '资源', value, onChange, disabled, ...source}: Props) {
  const {mode, values} = value;
  const descriptions = {
    all: `今后开放的${noun}也会自动允许。`,
    none: `当前和今后开放的${noun}均不允许。`,
    include: `只有选中的${noun}可以使用，新${noun}默认不允许。`,
    exclude: `选中的${noun}禁止使用，新${noun}默认允许。`,
  };

  function changeMode(next: string) {
    if (next === 'all' || next === 'none') onChange({mode: next});
    if (next === 'include' || next === 'exclude') onChange({mode: next, values: values ?? []});
  }

  return (
    <div className="grid min-w-0 gap-2">
      <Select value={mode} onValueChange={changeMode} disabled={disabled}>
        <SelectTrigger id={id} aria-label={label} className="w-full" aria-describedby={`${id}-description`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="all">全部允许</SelectItem>
          <SelectItem value="none">全部禁止</SelectItem>
          <SelectItem value="include">仅允许指定{noun}</SelectItem>
          <SelectItem value="exclude">排除指定{noun}</SelectItem>
        </SelectContent>
      </Select>
      <p id={`${id}-description`} className="text-xs text-muted-foreground">{descriptions[mode]}</p>
      {(mode === 'include' || mode === 'exclude') && (
        <>
          <ResourceSelect {...source} multiple id={`${id}-values`} value={values} max={MAX_SCOPE_VALUES}
            placeholder={`选择${noun}`} disabled={disabled} onChange={(items) => onChange({mode, values: items})} />
          {!values.length && <p role="status" className="text-xs text-destructive">请至少选择一项</p>}
        </>
      )}
    </div>
  );
}
