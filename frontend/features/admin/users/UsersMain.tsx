'use client';

import {useState} from 'react';
import {useSearchParams} from 'next/navigation';
import {Search} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {Table, TableBody, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {ADMIN_PAGE_SIZE} from '@/features/admin/constants';
import {Pagination, TableEmpty, TableSkeleton} from '@/components/common';
import {useAdminList} from '@/features/admin/hooks/use-admin-list';
import {AuthAdminService} from '@/lib/services/auth/admin';
import type {AdminUser} from '@/lib/services/auth';
import {toErrorMessage} from '@/lib/services/core';
import {BanUserDialog} from './BanUserDialog';
import {DisableUserDialog} from './DisableUserDialog';
import {EditUserDialog} from './EditUserDialog';
import {UserInventoryDialog} from './UserInventoryDialog';
import {UserPasswordDialog} from './UserPasswordDialog';
import {UserRow} from './UserRow';
import {UserWalletDialog} from './UserWalletDialog';
import {STATUS_FILTERS, statusParams, type StatusFilter} from './constants';

/**
 * 用户管理: 搜索、状态筛选, 编辑资料、修改密码、封禁、停用, 调整钱包和背包
 * 可从可疑名单带 ?keyword= 跳转过来
 */
export function UsersMain() {
  const searchParams = useSearchParams();
  const [status, setStatus] = useState<StatusFilter>('all');
  const {
    user: me,
    data,
    loading,
    current,
    setCurrent,
    keywordInput,
    setKeywordInput,
    handleSearch,
    reload: load,
  } = useAdminList(
      ({current: page, keyword: kw}) =>
        AuthAdminService.listUsers({current: page, size: ADMIN_PAGE_SIZE, keyword: kw || undefined, ...statusParams(status)}),
      [status],
      searchParams.get('keyword') ?? '',
  );

  const [editing, setEditing] = useState<AdminUser | null>(null);
  const [password, setPassword] = useState<AdminUser | null>(null);
  const [banning, setBanning] = useState<AdminUser | null>(null);
  const [disabling, setDisabling] = useState<AdminUser | null>(null);
  const [wallet, setWallet] = useState<AdminUser | null>(null);
  const [inventory, setInventory] = useState<AdminUser | null>(null);

  const runAction = async (action: () => Promise<unknown>, success: string) => {
    try {
      await action();
      toast.success(success);
      await load();
    } catch (err) {
      toast.error(toErrorMessage(err));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-2xl font-bold">用户管理</h1>

      <div className="flex flex-col gap-2 sm:flex-row">
        <form onSubmit={handleSearch} className="flex flex-1 gap-2">
          <Input
            placeholder="用户名或邮箱前缀"
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            className="sm:max-w-xs"
          />
          <Button type="submit" variant="secondary">
            <Search />
            搜索
          </Button>
        </form>
        <Select
          value={status}
          onValueChange={(value) => {
            setCurrent(1);
            setStatus(value as StatusFilter);
          }}
        >
          <SelectTrigger className="sm:w-36">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {STATUS_FILTERS.map((f) => (
              <SelectItem key={f.value} value={f.value}>
                {f.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="rounded-xl border bg-card">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>用户</TableHead>
              <TableHead>邮箱</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>最后登录</TableHead>
              <TableHead>注册时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {loading && !data ? (
              <TableSkeleton cols={6} />
            ) : data?.users.length ? (
              data.users.map((u) => (
                <UserRow
                  key={u.id}
                  user={u}
                  self={u.id === me?.id}
                  onEdit={() => setEditing(u)}
                  onPassword={() => setPassword(u)}
                  onWallet={() => setWallet(u)}
                  onInventory={() => setInventory(u)}
                  onBan={() => setBanning(u)}
                  onUnban={() => runAction(() => AuthAdminService.unbanUser(u.id), `已解除 ${u.username} 的封禁`)}
                  onDisable={() => setDisabling(u)}
                  onEnable={() => runAction(() => AuthAdminService.setUserDisabled(u.id, false), `已启用 ${u.username}`)}
                />
              ))
            ) : (
              <TableEmpty colSpan={6}>没有找到用户</TableEmpty>
            )}
          </TableBody>
        </Table>
      </div>

      <Pagination current={current} size={ADMIN_PAGE_SIZE} total={data?.total ?? 0} onChange={setCurrent} />

      <EditUserDialog user={editing} onClose={() => setEditing(null)} onSaved={load} />
      <UserPasswordDialog user={password} onClose={() => setPassword(null)} />
      <BanUserDialog user={banning} onClose={() => setBanning(null)} onSaved={load} />
      <DisableUserDialog user={disabling} onClose={() => setDisabling(null)} onSaved={load} />
      <UserWalletDialog user={wallet} onClose={() => setWallet(null)} />
      <UserInventoryDialog user={inventory} onClose={() => setInventory(null)} />
    </div>
  );
}
