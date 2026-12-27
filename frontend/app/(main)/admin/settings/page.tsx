import type {Metadata} from 'next';
import {SettingsMain} from '@/features/admin/settings';

export const metadata: Metadata = {title: '系统设置'};

export default function AdminSettingsPage() {
  return <SettingsMain />;
}
