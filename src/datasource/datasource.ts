import { CoreApp, DataSourceInstanceSettings, ScopedVars } from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';

import { Manifest } from '../shared/manifest';
import { manifestNameOf } from '../shared/registry';
import { MyDataSourceOptions, MyQuery } from './types';

export class DataSource extends DataSourceWithBackend<MyQuery, MyDataSourceOptions> {
  manifestName?: string;
  private manifestPromise?: Promise<Manifest>;

  constructor(instanceSettings: DataSourceInstanceSettings<MyDataSourceOptions>) {
    super(instanceSettings);
    this.manifestName = manifestNameOf(instanceSettings.jsonData);
  }

  /** The pinned manifest version, resolved by the backend from the app's registry. */
  loadManifest(): Promise<Manifest> {
    if (!this.manifestPromise) {
      this.manifestPromise = this.getResource<Manifest>('manifest').catch((e) => {
        this.manifestPromise = undefined;
        throw e;
      });
    }
    return this.manifestPromise;
  }

  getDefaultQuery(_: CoreApp): Partial<MyQuery> {
    return { params: {} };
  }

  // Dashboard variables are resolved here, so the backend (and alerting) always
  // receives concrete values.
  applyTemplateVariables(query: MyQuery, scopedVars: ScopedVars): MyQuery {
    const srv = getTemplateSrv();
    const params: Record<string, string | string[]> = {};
    for (const [key, value] of Object.entries(query.params ?? {})) {
      params[key] = Array.isArray(value)
        ? value.flatMap((v) => srv.replace(v, scopedVars, 'csv').split(','))
        : srv.replace(value, scopedVars, 'csv');
    }
    return { ...query, params };
  }

  filterQuery(query: MyQuery): boolean {
    return !!query.queryId;
  }
}
