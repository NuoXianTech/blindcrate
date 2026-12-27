import type {Metadata} from 'next';
import {ItemsMain} from '@/features/admin/items';

export const metadata: Metadata = {title: '物品管理'};

export default function AdminItemsPage() {
  return <ItemsMain />;
}
