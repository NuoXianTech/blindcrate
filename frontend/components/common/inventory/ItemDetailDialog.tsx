'use client';

import {useState} from 'react';
import {Eye, HandCoins, ScrollText, Sparkles} from 'lucide-react';
import {cn} from 'cn';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from '@/components/ui/dialog';
import {CollectibleInspectModal, type InspectableCollectible} from '@/components/common/inspect';
import {ItemImage, SellPriceText} from '@/components/common/item';
import {useQualities} from '@/components/common/site';
import type {UserItem} from '@/lib/services/inventory';
import type {BalanceItem} from '@/lib/services/wallet';
import {formatDateTime} from '@/lib/utils';
import {sellableQuantity} from './sell';

/**
 * 物品详情对话框的Props接口
 */
interface ItemDetailDialogProps {
  keepOne: boolean;
  settingsReady: boolean;
  /** 要查看的物品, null 时关闭 */
  item: UserItem | null;
  /** 货币列表, 用于展示售价的货币名称和小数位 */
  currencies: BalanceItem[];
  /** 关闭回调 */
  onClose: () => void;
  /** 查看该物品的记录 */
  onViewRecords: (item: UserItem) => void;
  /** 出售该物品, 不可出售的物品不显示按钮 */
  onSell: (item: UserItem) => void;
  /** 使用该物品, 不能在背包中使用的物品不显示按钮 */
  onUse: (item: UserItem) => void;
}

/**
 * 物品详情对话框
 */
export function ItemDetailDialog({item, currencies, keepOne, settingsReady, onClose, onViewRecords, onSell, onUse}: ItemDetailDialogProps) {
  const q = useQualities().qualityOf(item?.quality ?? 0);
  const [inspectItems, setInspectItems] = useState<InspectableCollectible[]>([]);

  const handleInspect = () => {
    if (!item) return;
    const currencyInfo = currencies.find((c) => c.currency === item.sell_currency);
    setInspectItems([{
      name: item.name,
      image_url: item.image_url,
      quality: item.quality,
      description: item.description,
      sell_price: item.sell_price,
      currency: item.sell_currency,
      decimals: currencyInfo?.decimals ?? 0,
      width: item.width,
      height: item.height,
    }]);
  };

  return (
    <>
      <Dialog open={!!item} onOpenChange={(open) => !open && onClose()}>
        <DialogContent className="sm:max-w-md">
          {item && (
            <>
              <DialogHeader className="flex-row items-center gap-4 text-left">
                <span className="flex size-16 shrink-0 items-center justify-center overflow-hidden rounded-lg border bg-card">
                  <ItemImage item={item} />
                </span>
                <div className="flex min-w-0 flex-col gap-1">
                  <DialogTitle className={cn('truncate', q.text)}>{item.name}</DialogTitle>
                  <DialogDescription className="flex flex-wrap items-center gap-2">
                    <span>{q.name}品质</span>
                    {item.is_placeholder ? (
                    <Badge variant="outline">已移除</Badge>
                  ) : (
                    !item.is_enabled && <Badge variant="outline">已下架</Badge>
                  )}
                  </DialogDescription>
                </div>
              </DialogHeader>

              {item.description && <p className="text-sm whitespace-pre-wrap text-muted-foreground">{item.description}</p>}
              {item.is_placeholder && <p className="text-sm text-muted-foreground">这个物品已被官方移除, 已有的仍保留在背包中。</p>}

              <dl className="grid grid-cols-2 gap-3 rounded-lg border bg-card p-4 text-sm">
                <Detail label="数量">
                  <span className="font-mono tabular-nums">{item.quantity}</span>
                </Detail>
                <Detail label="尺寸">
                  {item.width}×{item.height} 格
                </Detail>
                <Detail label="出售价格">
                  <SellPriceText item={item} currencies={currencies} />
                </Detail>
                <Detail label="首次获得">{formatDateTime(item.created_at)}</Detail>
              </dl>

              <DialogFooter>
                <Button variant="outline" onClick={handleInspect}>
                  <Eye />
                检视
                </Button>
                <Button variant="outline" onClick={() => onViewRecords(item)}>
                  <ScrollText />
                查看记录
                </Button>
                {item.sell_price > 0 && (
                  <Button variant={item.usable ? 'outline' : 'default'} disabled={!settingsReady || sellableQuantity(item, keepOne) === 0} onClick={() => onSell(item)}>
                    <HandCoins />
                    {!settingsReady ? '等待读取设置' : sellableQuantity(item, keepOne) === 0 ? '保留收藏' : '出售'}
                  </Button>
                )}
                {item.usable && (
                  <Button onClick={() => onUse(item)}>
                    <Sparkles />
                  使用
                  </Button>
                )}
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
      <CollectibleInspectModal items={inspectItems} onClose={() => setInspectItems([])} />
    </>
  );
}

/**
 * 详情里的一项
 */
function Detail({label, children}: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}
