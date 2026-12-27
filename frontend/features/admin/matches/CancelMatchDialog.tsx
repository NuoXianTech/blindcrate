'use client';

import {useState} from 'react';
import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {Label} from '@/components/ui/label';
import {Textarea} from '@/components/ui/textarea';
import {check} from '@/hooks/use-submit';
import {modeLabel} from '@/features/auction/mode';
import {MatchAdminService} from '@/lib/services/match/admin';
import type {AdminMatch} from '@/lib/services/match';

/**
 * 取消进行中的对局的二次确认, 需要填写原因
 */
export function CancelMatchDialog({match, onClose, onSaved}: {
  match: AdminMatch | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState('');

  const close = () => {
    setReason('');
    onClose();
  };

  return (
    <ConfirmDialog
      open={!!match}
      onClose={close}
      title={match ? `取消对局 #${match.id} ${modeLabel(match.mode)}` : ''}
      description="用于对局卡住等异常情况。取消后对局立即结束, 不结算, 玩家的入场代价退还、冻结的资金解冻; 无法撤销。"
      cancelLabel="返回"
      confirmLabel="取消对局"
      confirmDisabled={!reason.trim()}
      onConfirm={async () => {
        if (!match) return;
        check(reason.trim() ? null : '请填写取消原因');
        await MatchAdminService.cancelMatch(match.id, reason.trim());
        toast.success(`已取消对局 #${match.id}`);
        onSaved();
      }}
    >
      {(pending) => (
        <div className="flex flex-col gap-2">
          <Label htmlFor="cancel-match-reason">原因</Label>
          <Textarea
            id="cancel-match-reason"
            maxLength={255}
            placeholder="必填, 记录在操作日志中, 最多 255 个字符"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            disabled={pending}
          />
        </div>
      )}
    </ConfirmDialog>
  );
}
