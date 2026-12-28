import type {Metadata} from 'next';
import {LeaderboardsMain} from '@/features/admin/leaderboards';

export const metadata: Metadata = {title: '榜单管理'};

export default function AdminLeaderboardsPage() {
  return <LeaderboardsMain />;
}
