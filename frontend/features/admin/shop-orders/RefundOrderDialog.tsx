'use client';

import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {ShopAdminService} from '@/lib/services/shop/admin';
import type {AdminShopOrder} from '@/lib/services/shop';

/**
 * 订单退款的二次确认
 */
export function RefundOrderDialog({order, price, goods, onClose, onSaved}: {
  order: AdminShopOrder | null;
  /** 价格和商品的文字, 用于确认 */
  price: string;
  goods: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  return (
    <ConfirmDialog
      open={!!order}
      onClose={onClose}
      title={`退款订单 #${order?.id ?? ''} ${order?.name ?? ''} ×${order?.quantity ?? ''}`}
      description={`退还 ${price || '0'}, 收回 ${goods}; 价格中已下架的物品按回收价折成货币退还。用户的货币或物品不足以收回时不能退款。恢复库存和限购数量; 无法撤销。`}
      confirmLabel="退款"
      onConfirm={async () => {
        if (!order) return;
        await ShopAdminService.refundShopOrder(order.id);
        toast.success(`已退款订单 #${order.id}`);
        onSaved();
      }}
    />
  );
}
