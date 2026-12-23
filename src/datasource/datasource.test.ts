import type { DataSourceInstanceSettings } from '@grafana/data';

import { DataSource } from './datasource';
import type { MyDataSourceOptions } from './types';

const values: Record<string, string> = { status: 'archived', limit: '5' };

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({
    replace: (text = '') => text.replace(/\$(\w+)/g, (ref: string, name: string) => values[name] ?? ref),
  }),
}));

const ds = new DataSource({
  jsonData: { manifest: 'demo' },
} as unknown as DataSourceInstanceSettings<MyDataSourceOptions>);

describe('applyTemplateVariables (MAN-FR-19)', () => {
  it('resolves dashboard variables and names the params that used one', () => {
    const query = ds.applyTemplateVariables(
      { refId: 'A', queryId: 'items', params: { status: '$status', limit: '$limit', q: 'plain' } },
      {}
    );
    expect(query.params).toEqual({ status: 'archived', limit: '5', q: 'plain' });
    expect(query.variableParams).toEqual(['status', 'limit']);
  });

  it('drops a variableParams list a saved query carries when no param uses a variable', () => {
    const query = ds.applyTemplateVariables(
      { refId: 'A', queryId: 'items', params: { status: 'open' }, variableParams: ['status'] },
      {}
    );
    expect(query.variableParams).toBeUndefined();
  });
});
