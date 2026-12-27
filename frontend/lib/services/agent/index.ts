import {BaseService, captchaConfig} from '../core';

export interface AgentToken {
  id: number;
  name: string;
  ranked: boolean;
  expires_at: string;
  last_used_at: string | null;
}

export interface AgentAccess {
  settings: {
    enabled: boolean;
    pve: boolean;
    ai: boolean;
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

  static create(name: string, days: number, ranked: boolean, captcha?: string) {
    return this.post<{key: string; token: AgentToken}>('', {name, days, ranked}, captchaConfig(captcha));
  }

  static revoke(id: number) {
    return this.delete<null>(`/${id}`);
  }
}
