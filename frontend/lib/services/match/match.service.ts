import {BaseService, captchaConfig} from '../core';
import type {ListMatchesData, ListMatchesParams, MatchView, MatchmakingStatus} from './types';

export class MatchService extends BaseService {
  protected static readonly basePath = '';

  /** 当前用户的匹配状态 */
  static getMatchmaking() {
    return this.get<MatchmakingStatus>('/matchmaking');
  }

  /** 加入玩法的匹配队列, 凑够一局时立即开局, 此时 match_id 不为 null; 匹配或排位需要人机验证时必须带上令牌 */
  static joinMatchmaking(mode: string, captcha?: string) {
    return this.post<MatchmakingStatus>('/matchmaking', {mode}, captchaConfig(captcha));
  }

  /** 离开匹配队列, 已开局时无法离开 */
  static leaveMatchmaking() {
    return this.delete<null>('/matchmaking');
  }

  /** 当前用户参与过的对局, 从新到旧, 附带地图、成交和盈亏的摘要 */
  static listMatches(params: ListMatchesParams) {
    return this.get<ListMatchesData>('/matches', {params});
  }

  /** 当前用户进行中且还没释放的对局, 没有时为 null */
  static getCurrentMatch() {
    return this.get<MatchView | null>('/matches/current');
  }

  /** 当前用户参与的一局, 结束后仍可查看 */
  static getMatch(id: string) {
    return this.get<MatchView>(`/matches/${id}`);
  }
}
