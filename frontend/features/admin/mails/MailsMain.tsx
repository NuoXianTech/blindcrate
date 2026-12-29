'use client';

import {useEffect, useState} from 'react';
import {SquarePen} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {useAuth} from '@/features/auth';
import {useAdminCatalog} from '@/features/admin/hooks/use-admin-catalog';
import {ConditionAdminService} from '@/lib/services/condition/admin';
import {MailboxAdminService} from '@/lib/services/mailbox/admin';
import {emptyCatalog} from '@/features/admin/editors';
import type {ConditionCatalog} from '@/lib/services/condition';
import {toErrorMessage, type CodeLabel} from '@/lib/services/core';
import {ComposeDialog} from './ComposeDialog';
import {MailList} from './MailList';

export function MailsMain() {
  const {user: me} = useAuth();
  const isAdmin = !!me?.is_admin;
  const catalog = useAdminCatalog();
  const [types, setTypes] = useState<ConditionCatalog | null>(null);
  const [sources, setSources] = useState<CodeLabel[]>([]);

  const [composing, setComposing] = useState(false);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!isAdmin) return;
    ConditionAdminService.catalog('mailbox.receive')
        .then((data) => setTypes(data))
        .catch((err) => toast.error(toErrorMessage(err)));
    MailboxAdminService.listSources()
        .then((data) => setSources(data.sources))
        .catch((err) => toast.error(toErrorMessage(err)));
  }, [isAdmin]);

  if (!isAdmin) return null;
  const options = {items: catalog.items, currencies: catalog.currencies, types: types ?? emptyCatalog, conditionsLoaded: types !== null};

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">邮件列表</h1>
        <Button onClick={() => setComposing(true)} disabled={!catalog.loaded}>
          <SquarePen />
          写邮件
        </Button>
      </div>
      <MailList key={revision} options={options} sources={sources} />
      {composing && (
        <ComposeDialog
          options={options}
          onClose={() => setComposing(false)}
          onSaved={() => {
            setComposing(false);
            setRevision((v) => v + 1);
          }}
        />
      )}
    </div>
  );
}
