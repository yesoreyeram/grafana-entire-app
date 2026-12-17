import React, { useEffect, useState } from 'react';
import { Alert, Field, FieldSet, Input, RadioButtonGroup, SecretInput, Select, Stack, TextLink } from '@grafana/ui';
import { DataSourcePluginOptionsEditorProps } from '@grafana/data';
import { AUTH_LABELS, AuthType, formatRef, ManifestInput, parseRef } from '../../shared/manifest';
import { APP_ID, findVersion, loadRegistry, Registry } from '../../shared/registry';
import { MyDataSourceOptions, MySecureJsonData } from '../types';

interface Props extends DataSourcePluginOptionsEditorProps<MyDataSourceOptions, MySecureJsonData> {}

/**
 * A connection's settings:
 *  1. Manifest: which registry version it runs (authored in the Entire app, not here).
 *  2. Connection: URL plus the fields that version declares.
 *  3. Authentication: the auth types that version allows.
 */
export function ConfigEditor({ options, onOptionsChange }: Props) {
  const { jsonData, secureJsonFields, secureJsonData } = options;
  const [registry, setRegistry] = useState<Registry>();
  const [registryError, setRegistryError] = useState<string>();
  const ref = parseRef(jsonData.manifestRef);
  // The connection stores only the reference; the manifest is read from the registry.
  const manifest = registry ? findVersion(registry, jsonData.manifestRef)?.manifest : undefined;
  const error =
    registry && jsonData.manifestRef && !manifest
      ? `${jsonData.manifestRef} is not in the registry. Pick another version.`
      : registry && !jsonData.manifestRef
        ? 'Pick a manifest and version.'
        : undefined;

  useEffect(() => {
    loadRegistry()
      .then(setRegistry)
      .catch(() => setRegistryError('Could not read the manifest registry. Is the Entire app enabled?'));
  }, []);

  const setJsonData = (patch: Partial<MyDataSourceOptions>) =>
    onOptionsChange({ ...options, jsonData: { ...jsonData, ...patch } });

  const setSecret = (key: string, value: string) =>
    onOptionsChange({ ...options, secureJsonData: { ...secureJsonData, [key]: value } });

  const resetSecret = (key: string) =>
    onOptionsChange({
      ...options,
      secureJsonFields: { ...secureJsonFields, [key]: false },
      secureJsonData: { ...secureJsonData, [key]: '' },
    });

  // Pinning a version stores only its reference.
  const pin = (name: string, version: number) => setJsonData({ manifestRef: formatRef(name, version) });

  const manifestOptions = Object.keys(registry?.manifests ?? {}).map((n) => ({ label: n, value: n }));
  const versionOptions = (ref ? (registry?.manifests[ref.name]?.versions ?? []) : []).map((v) => ({
    label: `v${v.version}`,
    value: v.version,
    description: `Published ${new Date(v.publishedAt).toLocaleDateString()}`,
  }));
  const latestVersion = versionOptions[versionOptions.length - 1]?.value;

  const authTypes: AuthType[] = Array.from(new Set<AuthType>(['none', ...(manifest?.auth?.types ?? [])]));
  const authType = jsonData.authType ?? 'none';
  const apiKeyIn = manifest?.auth?.apiKey?.in ?? 'header';
  const apiKeyName = manifest?.auth?.apiKey?.name ?? (apiKeyIn === 'query' ? 'api_key' : 'X-API-Key');

  const secretField = (key: string, label: string, description?: string) => (
    <Field key={key} label={label} description={description}>
      <SecretInput
        width={40}
        isConfigured={!!secureJsonFields[key]}
        value={secureJsonData?.[key] ?? ''}
        onChange={(e) => setSecret(key, e.currentTarget.value)}
        onReset={() => resetSecret(key)}
      />
    </Field>
  );

  const connectionField = (f: ManifestInput) => {
    const label = f.label ?? f.key;
    if (f.type === 'secret') {
      return secretField(`config.${f.key}`, label, f.description);
    }
    const value = jsonData.config?.[f.key] ?? (f.default !== undefined ? String(f.default) : '');
    const setValue = (v: string) => setJsonData({ config: { ...jsonData.config, [f.key]: v } });
    if (f.type === 'select') {
      return (
        <Field key={f.key} label={label} description={f.description}>
          <Select
            width={40}
            value={value || null}
            options={(f.options ?? []).map((o) => ({ label: o, value: o }))}
            onChange={(o) => setValue(o?.value ?? '')}
          />
        </Field>
      );
    }
    return (
      <Field key={f.key} label={label} description={f.description}>
        <Input
          width={40}
          type={f.type === 'number' ? 'number' : 'text'}
          value={value}
          placeholder={f.placeholder}
          onChange={(e) => setValue(e.currentTarget.value)}
        />
      </Field>
    );
  };

  return (
    <>
      <FieldSet label="1. Manifest">
        <p>
          Manifests are written and versioned in the{' '}
          <TextLink href={`/a/${APP_ID}/manifests${ref ? `/${ref.name}` : ''}`} inline>
            Entire app
          </TextLink>
          . This connection runs one version of one manifest.
        </p>
        {registryError && <Alert severity="warning" title={registryError} />}
        <Stack gap={2}>
          <Field label="Manifest">
            <Select
              width={30}
              options={manifestOptions}
              value={ref?.name ?? null}
              placeholder="Choose a manifest"
              onChange={(o) => {
                const versions = registry?.manifests[o.value!]?.versions ?? [];
                pin(o.value!, versions[versions.length - 1].version);
              }}
            />
          </Field>
          <Field label="Version">
            <Select
              width={20}
              options={versionOptions}
              value={ref?.version ?? null}
              disabled={!ref}
              onChange={(o) => ref && pin(ref.name, o.value!)}
            />
          </Field>
        </Stack>
        {ref && latestVersion && ref.version < latestVersion && (
          <Alert severity="info" title={`v${latestVersion} of ${ref.name} is available`}>
            Choose it above and save to upgrade this connection.
          </Alert>
        )}
        {error && <Alert severity="warning" title={error} />}
      </FieldSet>

      {manifest && (
        <FieldSet label="2. Connection">
          <Field label="URL" description="Base URL; request paths from the manifest are added to it">
            <Input
              width={60}
              value={options.url}
              placeholder="https://api.example.com"
              onChange={(e) => onOptionsChange({ ...options, url: e.currentTarget.value })}
            />
          </Field>
          {(manifest.connection?.fields ?? []).map(connectionField)}
        </FieldSet>
      )}

      {manifest && (
        <FieldSet label="3. Authentication">
          <Field label="Auth type">
            <RadioButtonGroup<AuthType>
              options={authTypes.map((t) => ({ label: AUTH_LABELS[t] ?? t, value: t }))}
              value={authType}
              onChange={(v) => setJsonData({ authType: v })}
            />
          </Field>
          {authType === 'basic' && (
            <>
              <Field label="Username">
                <Input
                  width={40}
                  value={jsonData.username ?? ''}
                  onChange={(e) => setJsonData({ username: e.currentTarget.value })}
                />
              </Field>
              {secretField('password', 'Password')}
            </>
          )}
          {authType === 'bearer' && secretField('token', 'Token', 'Sent as "Authorization: Bearer <token>"')}
          {authType === 'apiKey' &&
            secretField(
              'apiKey',
              'API key',
              `Sent as ${apiKeyIn === 'query' ? 'query parameter' : 'header'} "${apiKeyName}"`
            )}
        </FieldSet>
      )}
    </>
  );
}
