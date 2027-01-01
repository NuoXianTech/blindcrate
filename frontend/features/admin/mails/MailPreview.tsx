import {bundleText, conditionText} from '@/features/admin/editors';
import type {AdminMail, MailBroadcastRequest} from '@/lib/services/mailbox';
import {formatDateTime} from '@/lib/utils';
import type {ComposeOptions} from './ComposeDialog';

/** 确认时展示即将提交的内容，查看详情时展示已发送的内容。 */
export function MailPreview({mail, options}: { mail: AdminMail | MailBroadcastRequest; options: ComposeOptions }) {
  const draft = 'include_new_users' in mail;
  const broadcast = draft ? mail : mail.broadcast;
  const attachments = bundleText(mail.attachments, options.items, options.currencies);
  const audience = draft ? (mail.include_new_users ? '全服玩家（含之后注册的玩家）' : '发送时已注册的玩家') :
    mail.broadcast ? (mail.broadcast.registered_before ? `${formatDateTime(mail.broadcast.registered_before)} 前注册的玩家` : '全服玩家（含之后注册的玩家）') :
    `${mail.username || '玩家'} #${mail.user_id}`;
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-3 text-sm wrap-anywhere [&>dt]:text-muted-foreground">
      <dt>标题</dt><dd className="font-medium">{mail.title}</dd>
      <dt>发件人</dt><dd>{mail.sender || '系统'}</dd>
      <dt>收件人</dt><dd>{audience}</dd>
      {broadcast && (
        <>
          <dt>收件条件</dt>
          <dd>{conditionText(broadcast.requirements, options.types)}</dd>
        </>
      )}
      <dt>附件</dt><dd className="whitespace-pre-wrap">{attachments.join('\n') || '无'}</dd>
      <dt>正文</dt><dd className="whitespace-pre-wrap">{mail.content || '无'}</dd>
      {draft ? (
        <><dt>有效期</dt><dd>{mail.expire_days ? `${mail.expire_days} 天` : '系统默认'}</dd></>
      ) : (
        <>
          <dt>发送时间</dt><dd>{formatDateTime(mail.created_at)}</dd>
          <dt>过期时间</dt><dd>{formatDateTime(mail.expires_at)}</dd>
          {mail.broadcast && (
            <>
              <dt>发送人</dt><dd>{mail.broadcast.created_username || mail.broadcast.created_by}</dd>
              <dt>投递统计</dt><dd>已投递 {mail.broadcast.expanded}{attachments.length > 0 && ` · 已领取 ${mail.broadcast.claimed}`}</dd>
              {mail.broadcast.revoked_at && (
                <><dt>撤回记录</dt><dd>{mail.broadcast.revoked_username || mail.broadcast.revoked_by} · {formatDateTime(mail.broadcast.revoked_at)}</dd></>
              )}
            </>
          )}
        </>
      )}
    </dl>
  );
}
