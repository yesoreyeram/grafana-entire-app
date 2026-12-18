import React from 'react';
import { Combobox, ComboboxOption, InlineField, Input, MultiCombobox } from '@grafana/ui';
import { ManifestInput } from '../../shared/manifest';
import { effectiveValue, paramError, ParamValue } from '../queryParams';

interface Props {
  param: ManifestInput;
  params: Record<string, ParamValue>;
  /** Dashboard variable references, e.g. `$region`, offered in every select. */
  variables: string[];
  refId: string;
  /** `run` is false while typing, so a query only runs once the input loses focus. */
  onChange: (key: string, value: ParamValue, run: boolean) => void;
  onBlur: () => void;
}

function toOptions(values: string[]): Array<ComboboxOption<string>> {
  return values.map((v) => ({ label: v, value: v }));
}

/** One query param, rendered by its manifest type (UI-FR-09). */
export function ParamField({ param: p, params, variables, refId, onChange, onBlur }: Props) {
  const value = effectiveValue(p, params);
  const error = paramError(p, value);
  const id = `entire-param-${refId}-${p.key}`;
  const declared = p.options ?? [];
  const options = toOptions([...declared, ...variables]);
  // Free text is only allowed when the manifest doesn't restrict the values (MAN-FR-19).
  const createCustomValue = declared.length === 0;

  const renderInput = () => {
    if (p.type === 'multiselect') {
      const current = Array.isArray(value) ? value : value !== undefined && value !== '' ? [value] : [];
      return (
        <MultiCombobox
          id={id}
          width={40}
          options={options}
          value={current}
          createCustomValue={createCustomValue}
          invalid={!!error}
          onChange={(selected) =>
            onChange(
              p.key,
              selected.map((o) => o.value),
              true
            )
          }
        />
      );
    }
    if (p.type === 'select') {
      return (
        <Combobox
          id={id}
          width={24}
          options={options}
          value={value !== undefined && value !== '' ? String(value) : null}
          isClearable
          createCustomValue={createCustomValue}
          invalid={!!error}
          onChange={(o) => onChange(p.key, o?.value ?? '', true)}
        />
      );
    }
    // Numbers use a text input so a dashboard variable such as `$limit` can be entered.
    return (
      <Input
        id={id}
        width={24}
        inputMode={p.type === 'number' ? 'decimal' : undefined}
        placeholder={p.placeholder ?? (p.type === 'number' ? 'Number or $variable' : undefined)}
        value={value !== undefined ? String(value) : ''}
        onChange={(e) => onChange(p.key, e.currentTarget.value, false)}
        onBlur={onBlur}
      />
    );
  };

  return (
    <InlineField
      label={p.label ?? p.key}
      htmlFor={id}
      tooltip={p.description}
      required={p.required}
      invalid={!!error}
      error={error}
    >
      {renderInput()}
    </InlineField>
  );
}
