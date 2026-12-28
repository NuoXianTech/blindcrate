'use client';

import {useState} from 'react';
import {nanoid} from 'nanoid';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from '@/components/ui/dialog';
import {Label} from '@/components/ui/label';
import {Textarea} from '@/components/ui/textarea';
import {ConditionEditor, fromConditionDrafts, type ConditionDraft} from '@/features/admin/editors';
import {FieldGroup, SwitchField} from '@/features/admin/venues/Fields';
import {SubmitButton} from '@/components/form';
import {check, useSubmit} from '@/hooks/use-submit';
import type {MailBroadcastRequest} from '@/lib/services/mailbox';
import {MailPreview} from './MailPreview';
import {MailboxAdminService} from '@/lib/services/mailbox/admin';
import type {ConditionType} from '@/lib/services/condition';
import type {AdminItem} from '@/lib/services/item';
import type {Currency} from '@/lib/services/wallet';
import {EMPTY_LETTER, LetterFields, fromLetterDraft, type LetterDraft} from './LetterFields';
import {MAX_RECIPIENTS, MAX_REQUIREMENTS, parseUserIDs} from './constants';

export interface ComposeOptions {
  items: AdminItem[];
  currencies: Currency[];
  types: ConditionType[];
  conditionsLoaded: boolean;
}

export function ComposeDialog({options, onClose, onSaved}: {
  options: ComposeOptions;
  onClose: () => void;
  onSaved: () => void;
}) {
  const {pending, submit} = useSubmit();
  const {items, currencies, types} = options;
  const [preview, setPreview] = useState<MailBroadcastRequest | null>(null);
  const [broadcast, setBroadcast] = useState(false);
  const [userIDs, setUserIDs] = useState('');
  const [letter, setLetter] = useState<LetterDraft>(EMPTY_LETTER);
  const [requirements, setRequirements] = useState<ConditionDraft[]>([]);
  const [includeNewUsers, setIncludeNewUsers] = useState(false);
  const [idempotencyKey, setIdempotencyKey] = useState<string | null>(null);

  // 修改内容后视为新的一次发送
  const change = <T, >(setter: (value: T) => void) => (value: T) => {
    setter(value);
    setIdempotencyKey(null);
  };

  const handleSubmit = submit(async () => {
    const key = idempotencyKey ?? nanoid();
    setIdempotencyKey(key);
    const body = {...fromLetterDraft(letter, currencies), idempotency_key: key};
    if (broadcast) {
      setPreview({
        ...body,
        requirements: fromConditionDrafts(requirements, types, '收件条件', currencies),
        include_new_users: includeNewUsers,
      });
      return;
    } else {
      const ids = parseUserIDs(userIDs);
      check(ids === null ? '用户 ID 需为正整数，用逗号、空格或换行分隔' : null);
      check(!ids!.length || ids!.length > MAX_RECIPIENTS ? `收件人需为 1–${MAX_RECIPIENTS} 人` : null);
      const {sent} = await MailboxAdminService.sendMails({...body, user_ids: ids!});
      toast.success(sent ? `已发送 ${sent} 封邮件` : '这封邮件已经发送过了');
    }
    onSaved();
  });

  const confirmBroadcast = submit(async () => {
    if (!preview) return;
    const created = await MailboxAdminService.createBroadcast(preview);
    toast.success(`已发送全服邮件「${created.title}」`);
    onSaved();
  });

  if (preview) {
    return (
      <Dialog open onOpenChange={(open) => !open && !pending && setPreview(null)}>
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl" showCloseButton={!pending}>
          <DialogHeader>
            <DialogTitle>确认发送全服邮件？</DialogTitle>
            <DialogDescription>邮件将发给所有符合条件的玩家。撤回邮件不会收回已领取的附件。</DialogDescription>
          </DialogHeader>
          <MailPreview mail={preview} options={options} />
          <DialogFooter>
            <Button variant="outline" onClick={() => setPreview(null)} disabled={pending}>返回修改</Button>
            <SubmitButton type="button" pending={pending} onClick={confirmBroadcast}>确认发送全服邮件</SubmitButton>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !pending && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>写邮件</DialogTitle>
          <DialogDescription>
            {broadcast ? '符合条件的玩家打开信箱时收到邮件，发送后只能撤回。' : '填写收件人和邮件内容，发送后无法撤回。'}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="flex flex-col gap-6" noValidate>
          <fieldset className="flex flex-wrap items-center gap-4 text-sm" disabled={pending}>
            <legend className="sr-only">收件范围</legend>
            <Label>
              <input type="radio" name="audience" className="accent-primary" checked={!broadcast}
                onChange={() => change(setBroadcast)(false)} />
              指定玩家
            </Label>
            <Label>
              <input type="radio" name="audience" className="accent-primary" checked={broadcast}
                disabled={!options.conditionsLoaded} onChange={() => change(setBroadcast)(true)} />
              全服邮件
            </Label>
          </fieldset>
          {broadcast ? (
            <FieldGroup title="收件条件" help={`玩家打开信箱时需满足全部条件，最多 ${MAX_REQUIREMENTS} 个`}>
              <SwitchField
                id="mail-broadcast-new-users"
                label="包含之后注册的玩家"
                help="关闭时只发给发送前已注册的玩家"
                checked={includeNewUsers}
                onChange={change(setIncludeNewUsers)}
                disabled={pending}
              />
              <ConditionEditor
                drafts={requirements}
                onChange={change(setRequirements)}
                types={types}
                items={items}
                currencies={currencies}
                max={MAX_REQUIREMENTS}
                empty="不限制收件条件"
                disabled={pending}
              />
            </FieldGroup>
          ) : (
            <FieldGroup title="收件人" help={`用逗号、空格或换行分隔，最多 ${MAX_RECIPIENTS} 人。任一玩家不存在时整批不发送。`}>
              <Textarea
                aria-label="收件人用户 ID"
                className="font-mono"
                placeholder="用户 ID，如 1, 2, 3"
                value={userIDs}
                onChange={(e) => change(setUserIDs)(e.target.value)}
                disabled={pending}
              />
            </FieldGroup>
          )}
          <LetterFields idPrefix="mail" draft={letter} onChange={change(setLetter)} items={items} currencies={currencies} disabled={pending} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={pending}>取消</Button>
            <SubmitButton pending={pending}>{broadcast ? '预览全服邮件' : '发送邮件'}</SubmitButton>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
