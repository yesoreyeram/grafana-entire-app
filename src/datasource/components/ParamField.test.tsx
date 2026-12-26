import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { ParamField } from './ParamField';
import { ManifestInput } from '../../shared/manifest';
import { ParamValue } from '../queryParams';

const renderField = (param: ManifestInput, params: Record<string, ParamValue> = {}, variables: string[] = []) => {
  const onChange = jest.fn();
  const onBlur = jest.fn();
  render(
    <ParamField param={param} params={params} variables={variables} refId="A" onChange={onChange} onBlur={onBlur} />
  );
  return { onChange, onBlur };
};

/** Types into a combobox and picks the highlighted option with Enter. */
function pick(input: HTMLElement, text: string) {
  fireEvent.change(input, { target: { value: text } });
  fireEvent.keyDown(input, { key: 'Enter' });
}

describe('ParamField select (UI-FR-09, MAN-FR-19)', () => {
  const status: ManifestInput = { key: 'status', label: 'Status', type: 'select', options: ['open', 'closed'] };

  it('shows the saved value, else the default', () => {
    renderField({ ...status, default: 'open' });
    expect(screen.getByRole('combobox', { name: 'Status' })).toHaveValue('open');
  });

  it('runs the query as soon as an option is picked', () => {
    const { onChange } = renderField(status);
    pick(screen.getByRole('combobox', { name: 'Status' }), 'clo');
    expect(onChange).toHaveBeenCalledWith('status', 'closed', true);
  });

  it('offers dashboard variables next to the declared options', () => {
    const { onChange } = renderField(status, {}, ['$state']);
    pick(screen.getByRole('combobox', { name: 'Status' }), '$sta');
    expect(onChange).toHaveBeenCalledWith('status', '$state', true);
  });

  it('flags a saved value that is not one of the declared options', () => {
    renderField(status, { status: 'pending' });
    expect(screen.getByRole('combobox', { name: 'Status' })).toHaveAttribute('aria-invalid', 'true');
  });
});

describe('ParamField multiselect (UI-FR-09)', () => {
  const tags: ManifestInput = { key: 'tags', label: 'Tags', type: 'multiselect', options: ['a', 'b', 'c'] };

  it('shows a single saved value as one selection', () => {
    renderField(tags, { tags: 'b' });
    expect(screen.getByText('b')).toBeInTheDocument();
  });

  it('names a saved value that is not one of the declared options', () => {
    renderField(tags, { tags: ['a', 'z'] });
    expect(screen.getByText('Tags: "z" is not one of the options')).toBeInTheDocument();
  });

  it('accepts dashboard variables among the values', () => {
    renderField(tags, { tags: ['a', '$tag'] });
    expect(screen.queryByText(/is not one of the options/)).not.toBeInTheDocument();
  });
});

describe('ParamField text and number (UI-FR-09)', () => {
  it('hints that a number param takes a number or a variable', () => {
    renderField({ key: 'limit', label: 'Limit', type: 'number' });
    const input = screen.getByRole('textbox', { name: 'Limit' });
    expect(input).toHaveAttribute('placeholder', 'Number or $variable');
    expect(input).toHaveAttribute('inputmode', 'decimal');
  });

  it('reports typing without running, and runs on blur', () => {
    const { onChange, onBlur } = renderField({ key: 'q', label: 'Search', placeholder: 'Find…' });
    const input = screen.getByPlaceholderText('Find…');
    fireEvent.change(input, { target: { value: 'x' } });
    expect(onChange).toHaveBeenCalledWith('q', 'x', false);
    fireEvent.blur(input);
    expect(onBlur).toHaveBeenCalledTimes(1);
  });
});
