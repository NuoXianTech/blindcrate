import {BaseService, captchaConfig} from '../core';

export interface AgentToken {
  id: number;
  name: string;
  use_items: boolean;
  ranked: boolean;
  expires_at: string;
  last_used_at: string | null;
}

export interface AgentAccess {
  settings: {
    enabled: boolean;
    pve: boolean;
    ranked: boolean;
    daily_limit: number;
    venues: string;
  };
  tokens: AgentToken[];
}

export class AgentService extends BaseService {
  protected static readonly basePath = '/agent-tokens';

  static list() {
    return this.get<AgentAccess>('');
  }

  static create(name: string, days: number, ranked: boolean, useItems: boolean, captcha?: string) {
    return this.post<{key: string; token: AgentToken}>('', {name, days, ranked, use_items: useItems}, captchaConfig(captcha));
  }

  static revoke(id: number) {
    return this.delete<null>(`/${id}`);
  }
}
