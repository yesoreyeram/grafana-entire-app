import { CoreApp, DataSourceInstanceSettings, ScopedVars } from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';

import { Manifest } from '../shared/manifest';
import { manifestNameOf } from '../shared/registry';
import { resolveParams } from './templateVariables';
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
  // receives concrete values. Array params keep values that contain commas (UI-FR-15).
  applyTemplateVariables(query: MyQuery, scopedVars: ScopedVars): MyQuery {
    const srv = getTemplateSrv();
    return { ...query, params: resolveParams(query.params ?? {}, scopedVars, srv.replace.bind(srv)) };
  }

  filterQuery(query: MyQuery): boolean {
    return !!query.queryId;
  }
}
