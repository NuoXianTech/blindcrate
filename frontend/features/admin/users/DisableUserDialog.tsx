'use client';

import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {AuthAdminService} from '@/lib/services/auth/admin';
import type {UserDialogProps} from './EditUserDialog';

/**
 * 停用用户的二次确认, 停用后无法登录直到重新启用
 */
export function DisableUserDialog({user, onClose, onSaved}: UserDialogProps) {
  return (
    <ConfirmDialog
      open={!!user}
      onClose={onClose}
      title={`停用 ${user?.username ?? ''}`}
      description="停用后该账号无法登录, 所有设备会立即下线, 直到重新启用。"
      confirmLabel="停用"
      onConfirm={async () => {
        if (!user) return;
        await AuthAdminService.setUserDisabled(user.id, true);
        toast.success(`已停用 ${user.username}`);
        onSaved();
      }}
    />
  );
}
