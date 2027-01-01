'use client';

import {useState} from 'react';
import {Check, ChevronsUpDown, X} from 'lucide-react';
import {cn} from 'cn';
import {Button} from '@/components/ui/button';
import {Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList} from '@/components/ui/command';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {useQualities} from '@/features/site';
import type {ResourceOption} from '@/lib/services/options';
import {type ResourceLoader, type ResourceSource, useResourceLoader, useResourcePages, useSelection} from './use-resource-options';

export type ResourceSelectProps = ResourceSource & {
  id?: string;
  placeholder: string;
  disabled?: boolean;
  /** 仅用于历史筛选，允许选择停用的资源。 */
  allowDisabled?: boolean;
  icon?: (value: string) => React.ReactNode;
} & (
  | {multiple?: false; clearLabel?: string; allowCustom?: boolean; maxLength?: number; value: string; onChange: (value: string) => void}
  | {multiple: true; value: string[]; onChange: (value: string[]) => void; max?: number}
);

export function ResourceSelect(props: ResourceSelectProps) {
  // 来源或权限变化时丢弃旧的名称缓存和搜索状态。
  return <Picker key={JSON.stringify([props.audience, props.source])} {...props} />;
}

function Picker(props: ResourceSelectProps) {
  const {id, disabled, placeholder, options} = props;
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const load = useResourceLoader(props);
  const values = props.multiple ? props.value : props.value ? [props.value] : [];
  const selected = new Set(values);
  const {labels, remember, failed, retry} = useSelection(load, options, values);
  const {qualityOf} = useQualities();

  function label(value: string) {
    const item = labels.get(value);
    if (!item) {
      if (!props.multiple && props.allowCustom) return value;
      if (load && !labels.has(value)) return failed ? value : '加载中…';
      return `不可用 · ${value}`;
    }
    return item.disabled ? `${item.label}（已停用）` : item.label;
  }

  function changeOpen(next: boolean) {
    setOpen(next);
    if (!next) setSearch('');
  }

  function remove(value: string) {
    if (props.multiple) props.onChange(values.filter((v) => v !== value));
  }

  const full = props.multiple && props.max !== undefined && values.length >= props.max;
  function choose(item: ResourceOption) {
    if (disabled) return;
    if (props.multiple && selected.has(item.value)) return remove(item.value);
    if (full || (item.disabled && !props.allowDisabled)) return;
    remember(item);
    if (props.multiple) props.onChange([...values, item.value]);
    else {
      props.onChange(item.value);
      changeOpen(false);
    }
  }

  function rows(items: readonly ResourceOption[]) {
    return (
      <CommandGroup>
        {items.map((item) => {
          const picked = selected.has(item.value);
          return (
            <CommandItem key={item.value} value={item.value} keywords={[item.label, item.hint ?? '']}
              disabled={(item.disabled && !props.allowDisabled) || (full && !picked)} onSelect={() => choose(item)}>
              {props.icon?.(item.value)}
              <span className={cn('truncate', item.quality && qualityOf(item.quality).text)}>{item.label}</span>
              {item.hint && <span className="truncate text-xs text-muted-foreground">{item.hint}</span>}
              {item.disabled && <span className="shrink-0 text-xs">已停用</span>}
              {picked && <><span className="sr-only">已选择</span><Check className="ml-auto" /></>}
            </CommandItem>
          );
        })}
      </CommandGroup>
    );
  }

  const first = labels.get(values[0]);
  return (
    <div className="w-full min-w-0 space-y-1.5">
      <Popover open={open && !disabled} onOpenChange={changeOpen} modal>
        <PopoverTrigger asChild>
          <Button id={id} type="button" variant="outline" disabled={disabled} className="w-full justify-between font-normal">
            {!props.multiple && first && props.icon?.(first.value)}
            <span className={cn('flex-1 truncate text-left', !values.length && 'text-muted-foreground',
                !props.multiple && first?.quality && qualityOf(first.quality).text)}>
              {!values.length ? placeholder : props.multiple ? `已选择 ${values.length} 项` : label(values[0])}
            </span>
            <ChevronsUpDown className="opacity-50" />
          </Button>
        </PopoverTrigger>
        <PopoverContent className="w-(--radix-popover-trigger-width) min-w-52 max-w-[calc(100vw-2rem)] p-0" align="start">
          <Command shouldFilter={!load} label={placeholder}>
            <CommandInput value={search} onValueChange={setSearch} maxLength={props.multiple ? 128 : props.maxLength ?? 128} placeholder="搜索名称或编码" />
            {!props.multiple && props.clearLabel && (
              <Button type="button" variant="ghost" size="sm" onClick={() => {
                props.onChange('');
                changeOpen(false);
              }}>{props.clearLabel}</Button>
            )}
            {!props.multiple && props.allowCustom && search.trim() && (
              <Button type="button" variant="ghost" size="sm" className="min-w-0 justify-start"
                onClick={() => choose({value: search.trim(), label: search.trim()})}>
                <span className="truncate">使用自定义值「{search.trim()}」</span>
              </Button>
            )}
            {load ? (
              <RemoteList key={search.trim()} search={search.trim()} load={load} rows={rows} />
            ) : (
              <CommandList>
                <CommandEmpty>没有匹配的选项</CommandEmpty>
                {rows(options ?? [])}
              </CommandList>
            )}
            {full && <p role="status" className="border-t p-2 text-xs text-muted-foreground">最多选择 {props.max} 项</p>}
          </Command>
        </PopoverContent>
      </Popover>
      {props.multiple && values.length > 0 && (
        <div className="flex max-h-32 flex-wrap gap-1 overflow-y-auto">
          {values.map((value) => (
            <Button key={value} type="button" size="xs" variant="secondary" disabled={disabled}
              className="max-w-full" aria-label={`移除${label(value)}`} onClick={() => remove(value)}>
              <span className="truncate">{label(value)}</span><X />
            </Button>
          ))}
        </div>
      )}
      {failed && <Button type="button" variant="ghost" size="xs" onClick={retry}>名称加载失败，点击重试</Button>}
    </div>
  );
}

function RemoteList({load, search, rows}: {
  load: ResourceLoader;
  search: string;
  rows: (items: ResourceOption[]) => React.ReactNode;
}) {
  const {page, status, next} = useResourcePages(load, search);
  return (
    <>
      <CommandList>
        {rows(page.items)}
        {status === 'ready' && !page.items.length && <CommandEmpty>没有匹配的选项</CommandEmpty>}
      </CommandList>
      {status === 'loading' ? (
        <p role="status" className="p-3 text-center text-sm text-muted-foreground">加载中…</p>
      ) : (status === 'error' || page.next_cursor) && (
        <Button type="button" variant="ghost" size="sm" onClick={next}>
          {status === 'error' ? '加载失败，重新查询' : '加载更多'}
        </Button>
      )}
    </>
  );
}
