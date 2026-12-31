import type {AdminItem} from '@/lib/services/item';
import type {Bundle} from '@/lib/services/reward';
import type {Currency} from '@/lib/services/wallet';
import {formatAmount} from '@/lib/utils';

/** 一组货币和物品的简短文字, 每行一项, 如 "100 筹码"、"旧怀表 ×2"; 找不到的货币显示代码, 找不到的物品显示 ID */
export function bundleText(bundle: Bundle, items: AdminItem[], currencies: Currency[]): string[] {
  return [
    ...(bundle.currencies ?? []).map((l) => {
      const currency = currencies.find((c) => c.code === l.currency);
      return `${formatAmount(l.amount, currency?.decimals ?? 0)} ${currency?.name ?? l.currency}`;
    }),
    ...(bundle.items ?? []).map((l) => `${items.find((i) => i.id === l.item_id)?.name ?? `#${l.item_id}`} ×${l.quantity}`),
  ];
}
