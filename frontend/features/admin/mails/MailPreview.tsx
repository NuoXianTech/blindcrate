import {bundleText} from '@/features/admin/editors';
import type {Condition, ConditionField, ParamValue} from '@/lib/services/condition';
import type {AdminMail, MailBroadcastRequest} from '@/lib/services/mailbox';
import type {Bundle} from '@/lib/services/reward';
import {formatDateTime} from '@/lib/utils';
import type {ComposeOptions} from './ComposeDialog';

function conditionText(condition: Condition, options: ComposeOptions): string {
  const type = options.types.find((t) => t.type === condition.type);
  const fields = Object.entries(condition.params ?? {}).map(([key, value]) => {
    const field = type?.fields?.find((f) => f.key === key);
    return `${field?.label ?? key} ${paramText(value, field, options)}`;
  });
  const label = type?.label ?? condition.type;
  return fields.length ? `${label}（${fields.join('，')}）` : label;
}

function paramText(value: ParamValue, field: ConditionField | undefined, options: ComposeOptions): string {
  const bundle = (b: Bundle) => bundleText(b, options.items, options.currencies).join('、');
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (typeof value === 'number' && field?.unit === 'bp') return `${value / 100}%`;
  if (typeof value === 'string' && value && field?.input === 'datetime') return formatDateTime(value);
  if (field?.type === 'bundle') return bundle(value as Bundle);
  if (Array.isArray(value)) {
    return value.map((v) => {
      if (typeof v !== 'object') return paramText(v, field, options);
      return 'type' in v ? conditionText(v, options) : bundle(v);
    }).join('、');
  }
  if (typeof value === 'object') return JSON.stringify(value);
  return field?.options?.find((o) => o.value === String(value))?.label ?? String(value);
}

/** 确认时展示即将提交的内容，查看详情时展示已发送的内容。 */
export function MailPreview({mail, options}: { mail: AdminMail | MailBroadcastRequest; options: ComposeOptions }) {
  const draft = 'include_new_users' in mail;
  const broadcast = draft ? mail : mail.broadcast;
  const conditions = broadcast?.requirements ?? [];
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
          <dd>{conditions.length ? (
            <ol className="list-decimal space-y-1 pl-4">
              {conditions.map((c, i) => <li key={i}>{conditionText(c, options)}</li>)}
            </ol>
          ) : '不限'}</dd>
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
