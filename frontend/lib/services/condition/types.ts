import type {Bundle} from '../reward';

export type ParamValue = string | number | boolean | number[] | string[] | Bundle | Bundle[];

export type Condition = ConditionGroup | ConditionLeaf;
export type GroupOp = 'and' | 'or' | 'not' | 'none' | 'at_least' | 'at_most' | 'exactly';
export type ConditionValue = string | number | boolean | (number | string)[];

export interface ConditionGroup {
  op: GroupOp;
  count?: number;
  children: Condition[];
}

export interface ConditionLeaf {
  fact: string;
  params?: Record<string, ConditionValue>;
  operator: string;
  value: ConditionValue;
}

export interface ConditionFact {
  key: string;
  label: string;
  category: string;
  description: string;
  kind: 'integer' | 'money' | 'boolean' | 'string' | 'enum' | 'timestamp' | 'set';
  operators: string[];
  choices?: string[];
  fields: ConditionField[];
}

export type ConditionScene = 'venue.entry' | 'mission.claim' | 'shop.purchase' | 'redeem.use' | 'mailbox.receive';

export type ConditionResult = {
  path: string;
  met: boolean;
  text: string;
} & ({
  op: GroupOp;
  count?: number;
  matched: number;
  total: number;
  children: ConditionResult[];
} | {
  fact: string;
  operator: string;
  current?: ConditionValue;
  value: ConditionValue;
});

export interface ConditionReport {
  result: ConditionResult;
  entries: {
    path: string;
    elapsed_ns: number;
    cached: boolean;
    reads?: {source: string; cached: boolean}[];
  }[];
}

export interface ConditionCatalog {
  scene?: ConditionScene;
  facts: ConditionFact[];
  max_depth: number;
  max_nodes: number;
  max_children: number;
  max_bytes: number;
}

/**
 * 参数的描述, 后台据此生成表单, 对应后端 params.Field; 条件、物品的使用效果和人机策略共用
 * 下拉框和输入建议的可选值由后端按当前的数据填好, 后端新增一种可选值来源时不用改前端
 */
export interface ConditionField {
  key: string;
  label: string;
  help: string;
  /** 值的类型: string / bool / int / int_list / string_list, 或结构化的 bundle(一组奖励) / bundle_list(几组奖励) */
  type: string;
  /**
   * 输入方式: text / textarea / datetime / number / switch,
   * select 从可选值中选一个, suggest 带输入建议也可以手动填写, multiselect 多选,
   * 结构化的类型与 type 相同
   */
  input: string;
  /** select、suggest 和 multiselect 的可选值 */
  options?: ConditionOption[];
  /** 整数的单位, bp 为基点, 按百分比输入 */
  unit?: string;
  /** 新建时的默认值 */
  default?: string;
  /** 字符串不能为空, 列表不能为空 */
  required: boolean;
}

/** 参数的一个可选值, 对应后端 params.Option */
export interface ConditionOption {
  value: string;
  label: string;
  /** 次要的说明, 如代码 */
  hint?: string;
  /** 按这个品质的颜色展示 */
  quality?: number;
  /** 不能新选, 已经选了的照常展示, 如已下架的物品 */
  disabled?: boolean;
}
