import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryEditor } from './QueryEditor';
import { DataSource } from '../datasource';
import { Manifest } from '../../shared/manifest';
import { MyQuery } from '../types';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({ getVariables: () => [{ name: 'limit' }] }),
}));

const manifest: Manifest = {
  name: 'demo',
  queries: [
    {
      id: 'items',
      label: 'Items',
      params: [
        { key: 'q', label: 'Search', required: true },
        { key: 'limit', label: 'Limit', type: 'number', default: 10, required: true },
        { key: 'note', label: 'Note' },
      ],
      request: { path: '/items' },
    },
    { id: 'users', label: 'Users', request: { path: '/users' } },
  ],
};

const renderEditor = (query: Partial<MyQuery>) => {
  const datasource = { loadManifest: () => Promise.resolve(manifest), manifestName: 'demo' } as unknown as DataSource;
  const onChange = jest.fn();
  const onRunQuery = jest.fn();
  render(
    <QueryEditor
      datasource={datasource}
      query={{ refId: 'A', queryId: 'items', ...query }}
      onChange={onChange}
      onRunQuery={onRunQuery}
    />
  );
  return { onChange, onRunQuery };
};

describe('QueryEditor required params (MAN-FR-07)', () => {
  it('flags an empty required param and not one filled by its default', async () => {
    renderEditor({ params: {} });
    expect(await screen.findByText('Search is required')).toBeInTheDocument();
    expect(screen.queryByText('Limit is required')).not.toBeInTheDocument();
    expect(screen.queryByText('Note is required')).not.toBeInTheDocument();
  });

  it('clears the error once the param has a value', async () => {
    renderEditor({ params: { q: 'abc' } });
    expect(await screen.findByDisplayValue('abc')).toBeInTheDocument();
    expect(screen.queryByText('Search is required')).not.toBeInTheDocument();
  });

  it('flags a required param whose default was cleared', async () => {
    renderEditor({ params: { q: 'abc', limit: '' } });
    expect(await screen.findByText('Limit is required')).toBeInTheDocument();
  });
});

describe('QueryEditor params (UI-FR-09)', () => {
  it('labels each param input so it can be found by name', async () => {
    renderEditor({ params: { q: 'abc' } });
    expect(await screen.findByRole('textbox', { name: /^Search/ })).toHaveValue('abc');
    expect(screen.getByRole('textbox', { name: /^Limit/ })).toHaveValue('10');
  });

  it('accepts a dashboard variable in a number param', async () => {
    renderEditor({ params: { q: 'abc', limit: '$limit' } });
    expect(await screen.findByDisplayValue('$limit')).toBeInTheDocument();
    expect(screen.queryByText(/must be a number/)).not.toBeInTheDocument();
  });

  it('flags a number param that is neither a number nor a variable', async () => {
    renderEditor({ params: { q: 'abc', limit: 'ten' } });
    expect(await screen.findByText('Limit must be a number or a dashboard variable')).toBeInTheDocument();
  });

  it('runs the query on blur, not on every keystroke', async () => {
    const { onChange, onRunQuery } = renderEditor({ params: { q: 'abc' } });
    const input = await screen.findByRole('textbox', { name: 'Note' });
    fireEvent.change(input, { target: { value: 'hi' } });
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ params: { q: 'abc', note: 'hi' } }));
    expect(onRunQuery).not.toHaveBeenCalled();
    fireEvent.blur(input);
    expect(onRunQuery).toHaveBeenCalledTimes(1);
  });
});

describe('QueryEditor live manifest changes (UI-FR-09)', () => {
  it('warns when the saved query is no longer in the manifest', async () => {
    renderEditor({ queryId: 'gone', params: {} });
    expect(await screen.findByText('Query "gone" is no longer in manifest demo')).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: /^Search/ })).not.toBeInTheDocument();
  });

  it('shows no warning before a query is chosen', async () => {
    renderEditor({ queryId: undefined });
    expect(await screen.findByRole('combobox', { name: 'Query' })).toBeInTheDocument();
    expect(screen.queryByText(/no longer in manifest/)).not.toBeInTheDocument();
  });
});

describe('QueryEditor loading the manifest (UI-FR-09)', () => {
  const renderWith = (loadManifest: () => Promise<Manifest>) =>
    render(
      <QueryEditor
        datasource={{ loadManifest, manifestName: 'demo' } as unknown as DataSource}
        query={{ refId: 'A' }}
        onChange={jest.fn()}
        onRunQuery={jest.fn()}
      />
    );

  it('shows a placeholder while the manifest loads', () => {
    renderWith(() => new Promise(() => {}));
    expect(screen.getByText('Loading manifest')).toBeInTheDocument();
  });

  it('shows the server message when the manifest cannot be loaded', async () => {
    renderWith(() => Promise.reject({ data: { message: 'manifest "demo" is not published' } }));
    expect(await screen.findByText('Could not load manifest demo')).toBeInTheDocument();
    expect(screen.getByText('manifest "demo" is not published')).toBeInTheDocument();
  });
});

describe('QueryEditor choosing a query (UI-FR-09)', () => {
  it('starts the new query from its defaults and runs it', async () => {
    const { onChange, onRunQuery } = renderEditor({ params: { q: 'abc' } });
    const picker = await screen.findByRole('combobox', { name: 'Query' });
    fireEvent.change(picker, { target: { value: 'Users' } });
    fireEvent.keyDown(picker, { key: 'Enter' });
    expect(onChange).toHaveBeenCalledWith({ refId: 'A', queryId: 'users', params: {} });
    expect(onRunQuery).toHaveBeenCalledTimes(1);
  });
});
