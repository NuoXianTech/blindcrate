'use client';

import {toast} from 'sonner';
import {ConfirmDialog} from '@/components/common';
import {SeasonAdminService} from '@/lib/services/season/admin';
import type {Season} from '@/lib/services/season';

/** 需要二次确认的操作: 删除未开始的赛季或提前结束进行中的赛季 */
export type SeasonAction = 'delete' | 'end';

const ACTIONS: Record<SeasonAction, { label: string; description: string }> = {
  delete: {
    label: '删除',
    description: '删除后无法恢复; 赛季还没有开始, 不会影响任何数据。',
  },
  end: {
    label: '提前结束',
    description: '结束时间改为现在, 之后的对局不再计入这个赛季, 赛季排行榜的名次随即固定; 结束后不能再恢复, 也不能修改时间。',
  },
};

/**
 * 删除或提前结束赛季的二次确认
 */
export function SeasonActionDialog({target, onClose, onSaved}: {
  target: { season: Season; action: SeasonAction } | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const action = target ? ACTIONS[target.action] : null;

  return (
    <ConfirmDialog
      open={!!target}
      onClose={onClose}
      title={`${action?.label ?? ''} ${target?.season.name ?? ''}`}
      description={action?.description}
      confirmLabel={action?.label}
      onConfirm={async () => {
        if (!target) return;
        if (target.action === 'delete') {
          await SeasonAdminService.deleteSeason(target.season.id);
          toast.success(`已删除 ${target.season.name}`);
        } else {
          await SeasonAdminService.endSeason(target.season.id);
          toast.success(`已结束 ${target.season.name}`);
        }
        onSaved();
      }}
    />
  );
}
