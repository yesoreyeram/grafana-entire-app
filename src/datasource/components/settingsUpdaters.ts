import { DataSourceSettings } from '@grafana/data';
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
