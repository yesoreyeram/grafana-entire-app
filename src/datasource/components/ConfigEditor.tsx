import React, { useEffect, useMemo, useState } from 'react';
import { css } from '@emotion/css';
import { DataSourcePluginOptionsEditorProps, GrafanaTheme2 } from '@grafana/data';
import {
  Alert,
  Combobox,
  Field,
  FieldSet,
  Input,
  RadioButtonGroup,
  SecretInput,
  TextLink,
  useStyles2,
} from '@grafana/ui';
import {
  AUTH_LABELS,
  AuthType,
  fieldValueError,
  isEmptyValue,
  Manifest,
  ManifestInput,
  resolveBaseUrl,
  urlType,
} from '../../shared/manifest';
import { APP_ID, loadRegistry, manifestNameOf, Registry } from '../../shared/registry';
import { MyDataSourceOptions, MySecureJsonData } from '../types';
import { RequestLimits } from './RequestLimits';
import { requiredProps, settingsUpdaters, withoutReadableSecrets } from './settingsUpdaters';
import { SqlConnection } from './SqlConnection';

interface Props extends DataSourcePluginOptionsEditorProps<MyDataSourceOptions, MySecureJsonData> {}

const getStyles = (theme: GrafanaTheme2) => ({
  resolved: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    padding: theme.spacing(0.75, 1),
    background: theme.colors.background.secondary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    display: 'inline-block',
  }),
});

/**
 * A connection's settings:
 *  1. Manifest: which manifest it follows (authored in the Entire app, not here).
 *  2. Connection: the URL (only when the manifest asks for one) and the manifest's connection fields.
 *  3. Authentication: the auth types the manifest allows.
 *  4. Limits: request timeout and response size limit.
 * A sql manifest's connection has a database server, credentials and TLS instead (SQL-FR-02), and
 * limits a statement's run time and rows (SQL-NFR-02).
 */
export function ConfigEditor({ options, onOptionsChange }: Props) {
  const styles = useStyles2(getStyles);
  const { jsonData, secureJsonFields, secureJsonData } = options;
  const [registry, setRegistry] = useState<Registry>();
  const [registryError, setRegistryError] = useState<string>();
  const [removedSecrets, setRemovedSecrets] = useState<string[]>([]);
  const name = manifestNameOf(jsonData);

  useEffect(() => {
    loadRegistry()
      .then(setRegistry)
      .catch(() => setRegistryError('Could not read the manifest registry. Is the Entire app enabled?'));
  }, []);

  const manifest = name ? registry?.manifests[name]?.current?.manifest : undefined;
  const error =
    registry && name && !manifest
      ? `Manifest "${name}" is not published in the registry.`
      : registry && !name
        ? 'Pick the manifest this connection follows.'
        : undefined;

  // A readable value under a secret field's key is dropped from the settings, so the next save
  // removes it; the warning stays after the drop (AUTH-FR-17).
  const readable = useMemo(
    () => (manifest ? withoutReadableSecrets(options, manifest) : undefined),
    [manifest, options]
  );
  const newlyRemoved = readable?.removed.filter((key) => !removedSecrets.includes(key)) ?? [];
  if (newlyRemoved.length > 0) {
    setRemovedSecrets([...removedSecrets, ...newlyRemoved]);
  }
  useEffect(() => {
    if (readable && readable.removed.length > 0) {
      onOptionsChange(readable.options);
    }
  }, [readable, onOptionsChange]);

  const { setJsonData, setSecret, resetSecret } = settingsUpdaters(options, onOptionsChange);
  const sqlDriver = manifest?.kind === 'sql' ? manifest.driver : undefined;

  const t = urlType(manifest);
  const authTypes: AuthType[] = Array.from(new Set<AuthType>(['none', ...(manifest?.auth?.types ?? [])]));
  const authType = jsonData.authType ?? 'none';
  const apiKeyIn = manifest?.auth?.apiKey?.in ?? 'header';
  const apiKeyName = manifest?.auth?.apiKey?.name ?? (apiKeyIn === 'query' ? 'api_key' : 'X-API-Key');

  // Required connection fields are marked and flagged while empty; the backend refuses
  // queries and Save & test until they are set (MAN-FR-03).
  const secretField = (key: string, label: string, description?: string, required?: boolean) => (
    <Field
      key={key}
      label={label}
      description={description}
      {...requiredProps(label, required, !secureJsonFields[key] && !secureJsonData?.[key])}
    >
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
      return secretField(`config.${f.key}`, label, f.description, f.required);
    }
    const value = jsonData.config?.[f.key] ?? '';
    const required = requiredProps(label, f.required, isEmptyValue(value) && isEmptyValue(f.default));
    const valueError = fieldValueError(f, value);
    const fieldProps = {
      label,
      description: f.description,
      ...required,
      invalid: required.invalid || !!valueError,
      error: required.error ?? valueError,
    };
    const setValue = (v: string) => setJsonData({ config: { ...jsonData.config, [f.key]: v } });
    if (f.type === 'select') {
      return (
        <Field key={f.key} {...fieldProps}>
          <Combobox
            id={`entire-config-${f.key}`}
            width={40}
            value={value || (f.default !== undefined ? String(f.default) : null)}
            options={(f.options ?? []).map((o) => ({ label: o, value: o }))}
            onChange={(o) => setValue(o.value)}
          />
        </Field>
      );
    }
    return (
      <Field key={f.key} {...fieldProps}>
        <Input
          id={`entire-config-${f.key}`}
          width={40}
          type={f.type === 'number' ? 'number' : 'text'}
          value={value}
          placeholder={f.placeholder ?? (f.default !== undefined ? String(f.default) : undefined)}
          onChange={(e) => setValue(e.currentTarget.value)}
        />
      </Field>
    );
  };

  return (
    <>
      <FieldSet label="Manifest">
        <p>
          Manifests are written and published in the{' '}
          <TextLink href={`/a/${APP_ID}/manifests${name ? `/${name}` : ''}`} inline>
            Entire app
          </TextLink>
          . This connection always uses the published version of the manifest it follows.
        </p>
        {registryError && <Alert severity="warning" title={registryError} />}
        <Field label="Follows manifest">
          <Combobox
            id="entire-config-manifest"
            width={40}
            options={Object.values(registry?.manifests ?? {})
              .filter((e) => e.current)
              .map((e) => ({ label: e.name, value: e.name, description: e.current?.manifest.description }))}
            value={name ?? null}
            placeholder="Choose a manifest"
            onChange={(o) => setJsonData({ manifest: o.value, manifestRef: undefined })}
          />
        </Field>
        {error && <Alert severity="warning" title={error} />}
      </FieldSet>

      {manifest && removedSecrets.length > 0 && <ReadableSecretsRemoved manifest={manifest} keys={removedSecrets} />}

      {manifest && sqlDriver && (
        <>
          <SqlConnection driver={sqlDriver} options={options} onOptionsChange={onOptionsChange} />
          {(manifest.connection?.fields ?? []).length > 0 && (
            <FieldSet label="Connection fields">{manifest.connection?.fields?.map(connectionField)}</FieldSet>
          )}
        </>
      )}

      {manifest && !sqlDriver && (
        <FieldSet label="Connection">
          {t === 'input' && (
            <Field
              label="URL"
              description={manifest.url?.description ?? 'Request paths from the manifest are added to it'}
            >
              <Input
                width={60}
                value={options.url}
                placeholder={manifest.url?.placeholder ?? 'https://api.example.com'}
                onChange={(e) => onOptionsChange({ ...options, url: e.currentTarget.value })}
              />
            </Field>
          )}
          {(manifest.connection?.fields ?? []).map(connectionField)}
          {t !== 'input' && (
            <Field
              label="Calls"
              description={
                t === 'static'
                  ? 'The manifest sets this URL. Connections only differ in credentials.'
                  : 'Built from the fields above by the manifest’s URL template.'
              }
            >
              <span className={styles.resolved}>{resolveBaseUrl(manifest, options.url, jsonData.config)}</span>
            </Field>
          )}
        </FieldSet>
      )}

      {manifest && !sqlDriver && (
        <FieldSet label="Authentication">
          <Field label="Auth type">
            <RadioButtonGroup<AuthType>
              options={authTypes.map((a) => ({ label: AUTH_LABELS[a] ?? a, value: a }))}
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

      {manifest && <RequestLimits jsonData={jsonData} onChange={setJsonData} sql={!!sqlDriver} />}
    </>
  );
}

/**
 * Says which secret fields had a readable value that the editor removed (AUTH-FR-17). Names the
 * fields, never the values.
 */
function ReadableSecretsRemoved({ manifest, keys }: { manifest: Manifest; keys: string[] }) {
  const labels = keys.map((key) => manifest.connection?.fields?.find((f) => f.key === key)?.label ?? key);
  return (
    <Alert severity="warning" title="Readable secret values removed">
      {labels.length === 1
        ? `${labels[0]} had a value stored where anyone who can read this connection sees it. Save to remove it, enter it again in its secret field, and consider rotating it.`
        : `${labels.join(', ')} had values stored where anyone who can read this connection sees them. Save to remove them, enter them again in their secret fields, and consider rotating them.`}
    </Alert>
  );
}
