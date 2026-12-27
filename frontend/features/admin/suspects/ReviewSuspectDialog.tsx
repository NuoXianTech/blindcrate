'use client';

import {useState} from 'react';
import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {Label} from '@/components/ui/label';
import {Textarea} from '@/components/ui/textarea';
import {RankedAdminService} from '@/lib/services/ranked/admin';
import type {Suspect} from '@/lib/services/ranked';

/**
 * 把一对可疑账号标记为已处理, 可以填写处理结果
 */
export function ReviewSuspectDialog({suspect, onClose, onSaved}: {
  suspect: Suspect | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [prevKey, setPrevKey] = useState('');
  const [note, setNote] = useState('');
  const key = suspect ? `${suspect.user_a.id}:${suspect.user_b.id}` : '';
  if (key !== prevKey) {
    setPrevKey(key);
    setNote(suspect?.review?.note ?? '');
  }

  return (
    <ConfirmDialog
      open={!!suspect}
      onClose={onClose}
      title={suspect ? `处理 ${suspect.user_a.username} 和 ${suspect.user_b.username}` : ''}
      description="标记后移出待处理, 之后两人又一起打了排位时重新进入待处理。封禁、停用请在用户管理中操作。"
      variant="default"
      confirmLabel="标记已处理"
      onConfirm={async () => {
        if (!suspect) return;
        await RankedAdminService.reviewSuspect({
          user_a: suspect.user_a.id,
          user_b: suspect.user_b.id,
          last_match_id: suspect.last_match_id,
          note: note.trim(),
        });
        toast.success(`已处理 ${suspect.user_a.username} 和 ${suspect.user_b.username}`);
        onSaved();
      }}
    >
      {(pending) => (
        <div className="flex flex-col gap-2">
          <Label htmlFor="review-suspect-note">处理结果</Label>
          <Textarea
            id="review-suspect-note"
            maxLength={255}
            placeholder="选填, 如已封禁、正常组队, 最多 255 个字符"
            value={note}
            onChange={(e) => setNote(e.target.value)}
            disabled={pending}
          />
        </div>
      )}
    </ConfirmDialog>
  );
}
