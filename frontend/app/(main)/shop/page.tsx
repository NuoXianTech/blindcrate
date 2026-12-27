import type {Metadata} from 'next';
import {ShopMain} from '@/features/shop';

export const metadata: Metadata = {title: '商城'};

export default function ShopPage() {
  return <ShopMain />;
}
