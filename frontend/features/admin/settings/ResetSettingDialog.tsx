'use client';

import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {SettingsAdminService} from '@/lib/services/settings/admin';
import type {SettingGroup} from '@/lib/services/settings';

/**
 * 恢复默认值的Props接口
 */
interface ResetSettingDialogProps {
  group: SettingGroup;
  open: boolean;
  /** 是否有未保存的修改 */
  dirty: boolean;
  onClose: () => void;
  /** 恢复成功后返回保存后的设置组 */
  onReset: (group: SettingGroup) => void;
}

/**
 * 恢复默认值的二次确认
 */
export function ResetSettingDialog({group, open, dirty, onClose, onReset}: ResetSettingDialogProps) {
  const hasSecret = group.fields.some((f) => f.secret);

  return (
    <ConfirmDialog
      open={open}
      onClose={onClose}
      title={`恢复${group.label}的默认值`}
      description={
        <>
          全部字段恢复为默认值并立即生效{hasSecret && ', 密钥字段会被清空'}{dirty && ', 未保存的修改也会丢失'}。恢复后不能撤销, 原来的值可以在操作日志中查到。
        </>
      }
      confirmLabel="恢复默认值"
      onConfirm={async () => {
        const updated = await SettingsAdminService.resetSetting(group.key);
        // 没有任何字段变化时后端不保存, 保存时间不变
        toast.success(updated.updated_at === group.updated_at ? '已经是默认值, 没有变化' : `已恢复${group.label}的默认值`);
        onReset(updated);
      }}
    />
  );
}
