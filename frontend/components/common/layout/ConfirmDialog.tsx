'use client';

import type {ReactNode} from 'react';
import {LoaderCircle} from 'lucide-react';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import {useSubmit} from '@/hooks/use-submit';

export interface ConfirmDialogProps {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode | ((pending: boolean) => ReactNode);
  confirmLabel?: ReactNode;
  cancelLabel?: ReactNode;
  variant?: 'default' | 'destructive';
  confirmDisabled?: boolean;
  /** 确认成功后是否自动关闭, 默认 true */
  closeOnConfirm?: boolean;
  /** 不传时只展示取消/关闭按钮 */
  onConfirm?: () => Promise<void>;
}

/**
 * 通用二次确认对话框, 内置提交中状态、防重复提交和错误提示
 */
export function ConfirmDialog({
  open,
  onClose,
  title,
  description,
  children,
  confirmLabel = '确认',
  cancelLabel = '取消',
  variant = 'destructive',
  confirmDisabled,
  closeOnConfirm = true,
  onConfirm,
}: ConfirmDialogProps) {
  const {pending, submit} = useSubmit();

  const handleConfirm = submit(async () => {
    if (!onConfirm) return;
    await onConfirm();
    if (closeOnConfirm) onClose();
  });

  return (
    <AlertDialog open={open} onOpenChange={(next) => !next && !pending && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          {description && <AlertDialogDescription>{description}</AlertDialogDescription>}
        </AlertDialogHeader>
        {typeof children === 'function' ? children(pending) : children}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{cancelLabel}</AlertDialogCancel>
          {onConfirm && (
            <AlertDialogAction
              variant={variant === 'destructive' ? 'destructive' : 'default'}
              disabled={pending || confirmDisabled}
              onClick={handleConfirm}
            >
              {pending && <LoaderCircle className="animate-spin" />}
              {confirmLabel}
            </AlertDialogAction>
          )}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
