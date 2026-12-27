import type {Metadata} from 'next';
import {StatsMain} from '@/features/stats';

export const metadata: Metadata = {title: '数据'};

export default function StatsPage() {
  return <StatsMain />;
}
