import {BaseService} from '../core';
import type {ResourceID, ResourcePage, ResourceQuery} from './types';

type ResourceKey<S extends string> = S extends 'item' ? ResourceID : string;

export class OptionsService extends BaseService {
  static player(source: 'venue' | 'history_venue' | 'currency' | 'match_item', query: ResourceQuery, signal?: AbortSignal) {
    return this.post<ResourcePage>(`/options/${source}/query`, query, {signal});
  }

  static admin<S extends string>(source: S, query: ResourceQuery<ResourceKey<S>>, signal?: AbortSignal) {
    return this.post<ResourcePage<ResourceKey<S>>>(`/admin/options/${encodeURIComponent(source)}/query`, query, {signal});
  }
}
