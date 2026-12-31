'use client';

import {ResourceSelect} from '@/components/form/ResourceSelect';

/** 下拉框里的物品 */
export interface ItemOption {
  id: number;
  name: string;
  quality: number;
}

/**
 * 物品下拉框的Props接口
 */
interface ItemComboboxProps {
  options: ItemOption[];
  /** 选中的物品 ID */
  value: number | null;
  onChange: (value: number) => void;
  placeholder: string;
  disabled?: boolean;
}

/**
 * 可按名称或编号搜索的物品下拉框
 */
export function ItemCombobox({options, value, onChange, placeholder, disabled}: ItemComboboxProps) {
  return (
    <ResourceSelect
      options={options.map(({id, name, quality}) => ({value: String(id), label: name, quality, hint: `#${id}`}))}
      value={value === null ? '' : String(value)}
      onChange={(id) => onChange(Number(id))}
      placeholder={placeholder}
      disabled={disabled}
    />
  );
}
