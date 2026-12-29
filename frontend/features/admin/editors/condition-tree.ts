import type {Condition, ConditionGroup} from '@/lib/services/condition';

export function nodeCount(node: Condition): number {
  return 'fact' in node ? 1 : 1 + node.children.reduce((sum, child) => sum + nodeCount(child), 0);
}

export function depth(node: Condition): number {
  return 'fact' in node ? 1 : 1 + Math.max(0, ...node.children.map(depth));
}

export function replace(root: Condition, target: Condition, next: Condition | null): Condition {
  if (root === target) return next ?? {op: 'and', children: []};
  if ('fact' in root) return root;
  return {...root, children: root.children.filter((c) => next || c !== target).map((c) => replace(c, target, next))};
}

function contains(root: Condition, child: Condition): boolean {
  return root === child || 'children' in root && root.children.some((c) => contains(c, child));
}

// 只遍历原树，插入的子树不再参与本次删除，允许向祖先组移动。
export function move(root: Condition, source: Condition, target: ConditionGroup, index: number): Condition | null {
  if (contains(source, target) || !contains(root, source) || !contains(root, target)) return null;
  function visit(node: Condition): Condition {
    if ('fact' in node) return node;
    const children = node.children.filter((c) => c !== source).map(visit);
    if (node === target) children.splice(index, 0, source);
    return {...node, children};
  }
  return visit(root);
}
