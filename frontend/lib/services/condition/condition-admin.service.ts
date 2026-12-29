import {BaseService} from '../core';
import type {ConditionCatalog} from './types';

export class ConditionAdminService extends BaseService {
  protected static readonly basePath = '/admin';

  static catalog(scene: string) {
    return this.get<ConditionCatalog>('/conditions/types', {params: {scene}});
  }
}
