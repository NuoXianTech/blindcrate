import {BaseService, captchaConfig} from '../core';
import type {ClaimAllMissionsResult, ClaimMissionResult, MissionsData} from './types';

export class MissionService extends BaseService {
  protected static readonly basePath = '/missions';

  /** 启用的任务, 按周期分组, 带当前周期的进度和领取情况 */
  static list() {
    return this.get<MissionsData>('');
  }

  /** 领取当前周期的奖励, 任务领取开启人机验证时必须带上令牌 */
  static claim(code: string, captcha?: string) {
    return this.post<ClaimMissionResult>(`/${encodeURIComponent(code)}/claim`, undefined, captchaConfig(captcha));
  }

  /** 一键领取当前全部可领任务奖励, 任务领取开启人机验证时只需验证一次 */
  static claimAll(captcha?: string) {
    return this.post<ClaimAllMissionsResult>('/claim-all', undefined, captchaConfig(captcha));
  }
}
