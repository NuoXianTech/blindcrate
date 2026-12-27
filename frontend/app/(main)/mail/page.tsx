import type {Metadata} from 'next';
import {MailMain} from '@/features/mailbox';

export const metadata: Metadata = {title: '邮件'};

export default function MailPage() {
  return <MailMain />;
}
