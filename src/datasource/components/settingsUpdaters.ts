import { DataSourceSettings } from '@grafana/data';
import { Manifest } from '../../shared/manifest';
import { MyDataSourceOptions, MySecureJsonData } from '../types';

type Options = DataSourceSettings<MyDataSourceOptions, MySecureJsonData>;

/** Immutable updates of a connection's jsonData and secureJsonData, shared by the settings sections. */
export function settingsUpdaters(options: Options, onOptionsChange: (o: Options) => void) {
  const { jsonData, secureJsonFields, secureJsonData } = options;
  return {
    setJsonData: (patch: Partial<MyDataSourceOptions>) =>
      onOptionsChange({ ...options, jsonData: { ...jsonData, ...patch } }),
    setSecret: (key: string, value: string) =>
      onOptionsChange({ ...options, secureJsonData: { ...secureJsonData, [key]: value } }),
    resetSecret: (key: string) =>
      onOptionsChange({
        ...options,
        secureJsonFields: { ...secureJsonFields, [key]: false },
        secureJsonData: { ...secureJsonData, [key]: '' },
      }),
  };
}

/** Field props that mark a required setting and flag it while it is empty. */
export function requiredProps(label: string, required: boolean | undefined, empty: boolean) {
  const missing = !!required && empty;
  return { required, invalid: missing, error: missing ? `${label} is required` : undefined };
}

/**
 * Settings without the readable `jsonData.config` values of fields the manifest declares `secret`
 * (AUTH-FR-17), and the keys it removed. Such a value is left behind when a field became secret
 * after the connection was set up, or was written through the API; everyone who can read the
 * connection sees it, and the backend never sends it (AUTH-FR-03). It is not copied into
 * `secureJsonData`: it has been exposed, so the user enters it again.
 */
export function withoutReadableSecrets(options: Options, manifest: Manifest): { options: Options; removed: string[] } {
  const config = options.jsonData.config ?? {};
  const removed = (manifest.connection?.fields ?? [])
    .filter((f) => f.type === 'secret' && Object.prototype.hasOwnProperty.call(config, f.key))
    .map((f) => f.key);
  if (removed.length === 0) {
    return { options, removed };
  }
  const kept = Object.fromEntries(Object.entries(config).filter(([key]) => !removed.includes(key)));
  return { options: { ...options, jsonData: { ...options.jsonData, config: kept } }, removed };
}
