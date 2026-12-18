import React from 'react';
import { render, screen } from '@testing-library/react';
import { QueryEditor } from './QueryEditor';
import { DataSource } from '../datasource';
import { Manifest } from '../../shared/manifest';
import { MyQuery } from '../types';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({ getVariables: () => [] }),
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
  ],
};

const renderEditor = (params: MyQuery['params']) => {
  const datasource = { loadManifest: () => Promise.resolve(manifest), manifestName: 'demo' } as unknown as DataSource;
  return render(
    <QueryEditor
      datasource={datasource}
      query={{ refId: 'A', queryId: 'items', params }}
      onChange={jest.fn()}
      onRunQuery={jest.fn()}
    />
  );
};

describe('QueryEditor required params (MAN-FR-07)', () => {
  it('flags an empty required param and not one filled by its default', async () => {
    renderEditor({});
    expect(await screen.findByText('Search is required')).toBeInTheDocument();
    expect(screen.queryByText('Limit is required')).not.toBeInTheDocument();
    expect(screen.queryByText('Note is required')).not.toBeInTheDocument();
  });

  it('clears the error once the param has a value', async () => {
    renderEditor({ q: 'abc' });
    expect(await screen.findByDisplayValue('abc')).toBeInTheDocument();
    expect(screen.queryByText('Search is required')).not.toBeInTheDocument();
  });

  it('flags a required param whose default was cleared', async () => {
    renderEditor({ q: 'abc', limit: '' });
    expect(await screen.findByText('Limit is required')).toBeInTheDocument();
  });
});
