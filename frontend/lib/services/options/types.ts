/** 资源代码和十进制 ID 均以字符串传输，避免浏览器舍入大整数。 */
export type ResourceID = `${bigint}`;

export interface ResourceOption<K extends string = string> {
  value: K;
  label: string;
  hint?: string;
  image?: string;
  quality?: number;
  disabled?: boolean;
}

export interface ResourcePage<K extends string = string> {
  items: ResourceOption<K>[];
  next_cursor?: string;
}

/** 仅用于已提交的授权。编辑中的空选择不能自动转换成 all。 */
export type ResourceScope<K extends string = string> =
  | {mode: 'all' | 'none'; values?: never}
  | {mode: 'include' | 'exclude'; values: [K, ...K[]]};

export type ResourceQuery<K extends string = string> =
  | {search?: string; cursor?: string; limit?: number; values?: never}
  | {values: readonly [K, ...K[]]; search?: never; cursor?: never; limit?: never};
