import type {Metadata} from 'next';
import {CurrenciesMain} from '@/features/admin/currencies';

export const metadata: Metadata = {title: '货币管理'};

export default function AdminCurrenciesPage() {
  return <CurrenciesMain />;
}
