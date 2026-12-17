import React, { useState } from 'react';
import {
  Alert,
  Button,
  CodeEditor,
  Field,
  FieldSet,
  Input,
  RadioButtonGroup,
  SecretInput,
  Select,
  Stack,
} from '@grafana/ui';
import { DataSourcePluginOptionsEditorProps } from '@grafana/data';
import {
  AuthType,
  ManifestInput,
  MyDataSourceOptions,
  MySecureJsonData,
  parseManifest,
  SAMPLE_MANIFEST,
} from '../types';

interface Props extends DataSourcePluginOptionsEditorProps<MyDataSourceOptions, MySecureJsonData> {}

const AUTH_LABELS: Record<AuthType, string> = { none: 'No auth', basic: 'Basic auth', apiKey: 'API key' };

/**
 * The config page has three parts:
 *  1. Manifest: authored here as JSON.
 *  2. Connection: URL plus the fields the manifest declares, rendered from it.
 *  3. Authentication: the auth types the manifest allows, rendered from it.
 */
export function ConfigEditor({ options, onOptionsChange }: Props) {
  const { jsonData, secureJsonFields, secureJsonData } = options;
  const [draft, setDraft] = useState(jsonData.manifest ?? '');
  const { manifest, error } = parseManifest(jsonData.manifest);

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

  const saveManifest = (text: string) => {
    setDraft(text);
    setJsonData({ manifest: text });
  };

  const authTypes: AuthType[] = Array.from(new Set<AuthType>(['none', ...(manifest?.auth?.types ?? [])]));
  const authType = jsonData.authType ?? 'none';
  const apiKeyIn = manifest?.auth?.apiKey?.in ?? 'header';
  const apiKeyName = manifest?.auth?.apiKey?.name ?? (apiKeyIn === 'query' ? 'api_key' : 'X-API-Key');

  const renderConnectionField = (f: ManifestInput) => {
    const label = f.label ?? f.key;
    const value = jsonData.config?.[f.key] ?? (f.default !== undefined ? String(f.default) : '');
    const setValue = (v: string) => setJsonData({ config: { ...jsonData.config, [f.key]: v } });
    if (f.type === 'secret') {
      const secretKey = `config.${f.key}`;
      return (
        <Field key={f.key} label={label} description={f.description}>
          <SecretInput
            width={40}
            isConfigured={!!secureJsonFields[secretKey]}
            value={secureJsonData?.[secretKey] ?? ''}
            placeholder={f.placeholder}
            onChange={(e) => setSecret(secretKey, e.currentTarget.value)}
            onReset={() => resetSecret(secretKey)}
          />
        </Field>
      );
    }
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
          Describe the API as JSON: connection fields, auth types and queries. The sections below and the query editor
          are generated from it.
        </p>
        <Stack direction="column" gap={1}>
          <CodeEditor
            language="json"
            height={360}
            value={draft}
            showLineNumbers
            showMiniMap={false}
            onBlur={saveManifest}
            onSave={saveManifest}
          />
          <Stack gap={1}>
            <Button
              variant="secondary"
              icon="file-alt"
              onClick={() => saveManifest(JSON.stringify(SAMPLE_MANIFEST, null, 2))}
            >
              Load sample manifest
            </Button>
            {!jsonData.manifest && (
              <Button
                variant="secondary"
                onClick={() =>
                  onOptionsChange({
                    ...options,
                    url: 'https://jsonplaceholder.typicode.com',
                    jsonData: { ...jsonData, manifest: JSON.stringify(SAMPLE_MANIFEST, null, 2) },
                  })
                }
              >
                Load sample with its URL
              </Button>
            )}
          </Stack>
          {error && (
            <Alert severity={manifest ? 'warning' : 'info'} title="Manifest">
              {error}
            </Alert>
          )}
        </Stack>
      </FieldSet>

      {manifest && (
        <FieldSet label="2. Connection">
          <Field label="URL" description="Base URL; every request path in the manifest is added to it">
            <Input
              width={60}
              value={options.url}
              placeholder="https://api.example.com"
              onChange={(e) => onOptionsChange({ ...options, url: e.currentTarget.value })}
            />
          </Field>
          {(manifest.connection?.fields ?? []).map(renderConnectionField)}
        </FieldSet>
      )}

      {manifest && (
        <FieldSet label="3. Authentication">
          <Field label="Auth type">
            <RadioButtonGroup<AuthType>
              options={authTypes.map((t) => ({ label: AUTH_LABELS[t], value: t }))}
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
              <Field label="Password">
                <SecretInput
                  width={40}
                  isConfigured={!!secureJsonFields.password}
                  value={secureJsonData?.password ?? ''}
                  onChange={(e) => setSecret('password', e.currentTarget.value)}
                  onReset={() => resetSecret('password')}
                />
              </Field>
            </>
          )}
          {authType === 'apiKey' && (
            <Field
              label="API key"
              description={`Sent as ${apiKeyIn === 'query' ? 'query parameter' : 'header'} "${apiKeyName}"`}
            >
              <SecretInput
                width={40}
                isConfigured={!!secureJsonFields.apiKey}
                value={secureJsonData?.apiKey ?? ''}
                onChange={(e) => setSecret('apiKey', e.currentTarget.value)}
                onReset={() => resetSecret('apiKey')}
              />
            </Field>
          )}
        </FieldSet>
      )}
    </>
  );
}
