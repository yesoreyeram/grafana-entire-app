import { DataSourceSettings } from '@grafana/data';
import { Manifest } from '../../shared/manifest';
import { MyDataSourceOptions, MySecureJsonData } from '../types';
import { withoutReadableSecrets } from './settingsUpdaters';

const manifest: Manifest = {
  name: 'demo',
  connection: {
    fields: [
      { key: 'tenant', label: 'Tenant' },
      { key: 'key', label: 'Signing key', type: 'secret' },
      { key: 'pin', label: 'PIN', type: 'secret' },
    ],
  },
  queries: [{ id: 'items', request: { path: '/items' } }],
};

const settings = (config?: Record<string, string>) =>
  ({
    jsonData: { manifest: 'demo', authType: 'none', config },
    secureJsonFields: { 'config.key': true },
    secureJsonData: {},
  }) as unknown as DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;

describe('withoutReadableSecrets (AUTH-FR-17)', () => {
  it.each([
    ['no config', undefined],
    ['no secret keys', { tenant: 'acme' }],
  ])('returns the same settings when there is %s', (_, config) => {
    const options = settings(config);
    expect(withoutReadableSecrets(options, manifest)).toEqual({ options, removed: [] });
    expect(withoutReadableSecrets(options, manifest).options).toBe(options);
  });

  it('removes every readable value under a secret key, empty ones too, and keeps the rest', () => {
    const options = settings({ tenant: 'acme', key: 'leaked', pin: '' });
    const { options: cleaned, removed } = withoutReadableSecrets(options, manifest);
    expect(removed).toEqual(['key', 'pin']);
    expect(cleaned.jsonData).toEqual({ manifest: 'demo', authType: 'none', config: { tenant: 'acme' } });
    expect(cleaned.secureJsonFields).toEqual({ 'config.key': true });
    expect(cleaned.secureJsonData).toEqual({});
    expect(options.jsonData.config).toEqual({ tenant: 'acme', key: 'leaked', pin: '' });
  });

  it('keeps a value whose key the manifest does not declare secret', () => {
    const noFields: Manifest = { ...manifest, connection: undefined };
    expect(withoutReadableSecrets(settings({ key: 'plain' }), noFields).removed).toEqual([]);
  });
});
