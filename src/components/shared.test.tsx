import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { NewConnectionModal } from './shared';

describe('NewConnectionModal (UI-NFR-06)', () => {
  const open = (defaultManifest?: string, onCreate = jest.fn(() => Promise.resolve())) =>
    render(
      <NewConnectionModal
        isOpen
        manifests={['demo', 'shop']}
        defaultManifest={defaultManifest}
        onDismiss={jest.fn()}
        onCreate={onCreate}
      />
    );

  it('labels the manifest picker and the name input', () => {
    open('demo');
    expect(screen.getByRole('combobox', { name: 'Manifest' })).toHaveValue('demo');
    expect(screen.getByRole('textbox', { name: 'Connection name' })).toHaveAttribute('placeholder', 'demo (prod)');
  });

  it('cannot create until a manifest is chosen', () => {
    open();
    expect(screen.getByRole('combobox', { name: 'Manifest' })).toHaveValue('');
    expect(screen.getByRole('button', { name: /create/i })).toBeDisabled();
  });

  it('creates a connection for the chosen manifest with a default name', async () => {
    const onCreate = jest.fn(() => Promise.resolve());
    open('shop', onCreate);
    fireEvent.click(screen.getByRole('button', { name: /create/i }));
    await waitFor(() => expect(onCreate).toHaveBeenCalledWith('shop connection', 'shop'));
  });
});
