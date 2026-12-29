import {BaseService} from '../core';
import type {Condition, ConditionCatalog, ConditionReport, ConditionScene, ConditionValue} from './types';

export class ConditionAdminService extends BaseService {
  protected static readonly basePath = '/admin';

  static async catalog(scene: ConditionScene) {
    const catalog = await this.get<ConditionCatalog>('/conditions/types', {params: {scene}});
    return {...catalog, scene};
  }

  static simulate(scene: ConditionScene, expression: Condition, input: {user_id: string} | {values: Record<string, ConditionValue>}) {
    return this.post<ConditionReport>('/conditions/simulate', {scene, expression, ...input});
  }
}
