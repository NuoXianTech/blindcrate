import type {ResourceScope} from './types';

export const MAX_SCOPE_VALUES = 256;

export type ScopeDraft<K extends string = string> =
  | {mode: 'all' | 'none'; values?: never}
  | {mode: 'include' | 'exclude'; values: K[]};

/** 空选择只能留在编辑器内，禁止隐式放宽权限。 */
export function readScope<K extends string>(draft: ScopeDraft<K>): ResourceScope<K> | null {
  const {mode, values} = draft;
  if (mode === 'all' || mode === 'none') return values === undefined ? {mode} : null;
  if (mode !== 'include' && mode !== 'exclude') return null;
  if (!values?.length || values.length > MAX_SCOPE_VALUES || new Set(values).size !== values.length) return null;
  if (values.some((key) => !key || key.trim() !== key)) return null;
  return {mode, values: [values[0], ...values.slice(1)]};
}
