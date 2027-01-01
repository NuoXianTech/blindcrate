import type {ResourceScope} from '../options';
import {BaseService, captchaConfig} from '../core';

export interface AgentAutomation {
  checkin: boolean;
  claim_mail: boolean;
  claim_missions: boolean;
  buy_shop: boolean;
  sell_collectibles: boolean;
}

export interface AgentLimits extends AgentAutomation {
  disable_pve: boolean;
  daily_games: number;
  max_carry: number;
  daily_spend?: Record<string, number>;
  venues: ResourceScope;
  items?: number[];
  history: boolean;
}

export interface AgentPermissions {
  limits: AgentLimits;
  name: string;
  use_items: boolean;
  ranked: boolean;
}

export interface AgentToken extends AgentPermissions {
  id: number;
  revision: number;
  paused: boolean;
  expires_at: string;
  last_used_at: string | null;
}

export interface AgentAccess {
  version: string;
  settings: AgentAutomation & {
    checkin_requires_captcha: boolean;
    mission_requires_captcha: boolean;
    shop_requires_captcha: boolean;
    enabled: boolean;
    pve: boolean;
    ranked: boolean;
    daily_limit: number;
    venue_mode: ResourceScope['mode'];
  };
  tokens: AgentToken[];
}

export class AgentService extends BaseService {
  protected static readonly basePath = '/agent-tokens';

  static list() {
    return this.get<AgentAccess>('');
  }

  static create(name: string, days: number, ranked: boolean, useItems: boolean, limits: AgentLimits, captcha?: string) {
    return this.post<{key: string; token: AgentToken}>('', {name, days, ranked, use_items: useItems, limits}, captchaConfig(captcha));
  }

  static update(token: AgentToken, change: {permissions: AgentPermissions} | {paused: boolean}, captcha?: string) {
    return this.patch<AgentToken>(`/${token.id}`, {revision: token.revision, ...change}, captchaConfig(captcha));
  }

  static revoke(id: number) {
    return this.delete<null>(`/${id}`);
  }
}
