import { CoreApp, DataSourceInstanceSettings, ScopedVars } from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';

import { Manifest, parseManifest } from '../shared/manifest';
import { MyDataSourceOptions, MyQuery } from './types';

export class DataSource extends DataSourceWithBackend<MyQuery, MyDataSourceOptions> {
  manifest?: Manifest;
  manifestError?: string;

  constructor(instanceSettings: DataSourceInstanceSettings<MyDataSourceOptions>) {
    super(instanceSettings);
    const { manifest, error } = parseManifest(instanceSettings.jsonData.manifest);
    this.manifest = manifest;
    this.manifestError = error;
  }

  getDefaultQuery(_: CoreApp): Partial<MyQuery> {
    return { queryId: this.manifest?.queries[0]?.id, params: {} };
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
