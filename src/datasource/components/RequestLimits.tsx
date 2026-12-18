import React from 'react';
import { Field, FieldSet, Input } from '@grafana/ui';
import { MyDataSourceOptions } from '../types';

/** Bounds enforced by the backend (pkg/models/limits.go, HTTP-NFR-01 and HTTP-NFR-02). */
export const TIMEOUT_DEFAULT_SECONDS = 30;
export const TIMEOUT_MAX_SECONDS = 120;
export const RESPONSE_LIMIT_MAX_MIB = 20;

type LimitKey = 'timeout' | 'responseLimitMiB';

/** Returns why a limit value is invalid, or undefined when it is unset or a whole number in 1..max. */
export function limitError(value: number | undefined, max: number, unit: string): string | undefined {
  if (value === undefined) {
    return undefined;
  }
  return Number.isInteger(value) && value >= 1 && value <= max
    ? undefined
    : `Enter a whole number of ${unit} from 1 to ${max}`;
}

/** Parses an input's text; an empty input clears the setting so the default applies. */
export function parseLimit(text: string): number | undefined {
  return text.trim() === '' ? undefined : Number(text);
}

interface Props {
  jsonData: MyDataSourceOptions;
  onChange: (patch: Partial<MyDataSourceOptions>) => void;
}

/** Per-connection request timeout and response size limit. */
export function RequestLimits({ jsonData, onChange }: Props) {
  const field = (key: LimitKey, label: string, description: string, max: number, unit: string, placeholder: number) => {
    const error = limitError(jsonData[key], max, unit);
    return (
      <Field label={label} description={description} invalid={!!error} error={error}>
        <Input
          id={`entire-config-${key}`}
          data-testid={`entire-config-${key}`}
          width={20}
          type="number"
          min={1}
          max={max}
          step={1}
          suffix={unit}
          placeholder={String(placeholder)}
          value={jsonData[key] ?? ''}
          onChange={(e) => onChange({ [key]: parseLimit(e.currentTarget.value) })}
        />
      </Field>
    );
  };

  return (
    <FieldSet label="Limits">
      {field(
        'timeout',
        'Timeout',
        `How long a request may take before it fails. Up to ${TIMEOUT_MAX_SECONDS} seconds; empty uses ${TIMEOUT_DEFAULT_SECONDS}.`,
        TIMEOUT_MAX_SECONDS,
        'seconds',
        TIMEOUT_DEFAULT_SECONDS
      )}
      {field(
        'responseLimitMiB',
        'Response size limit',
        `Larger responses fail the query. Up to ${RESPONSE_LIMIT_MAX_MIB} MiB; empty uses ${RESPONSE_LIMIT_MAX_MIB}.`,
        RESPONSE_LIMIT_MAX_MIB,
        'MiB',
        RESPONSE_LIMIT_MAX_MIB
      )}
    </FieldSet>
  );
}
