import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { App } from '@/App';

describe('VaultTab Lifecycle & Reference Guard', () => {
  it('stores credential as vault:// handle without rendering plaintext secret and blocks referenced delete', async () => {
    render(<App initialRoute="settings" />);

    fireEvent.click(await screen.findByTestId('settings-nav-vault', undefined, { timeout: 5000 }));
    await screen.findByTestId('vault-tab');

    // Referenced credential (refCount=1) prompts ConfirmDialog and cannot be deleted
    fireEvent.click(screen.getByTestId('vault-delete-vault://ssh/demo_jp01'));
    await screen.findByTestId('vault-delete-confirm');
    fireEvent.click(screen.getByTestId('vault-delete-confirm-confirm'));
    const errAlert = await screen.findByTestId('vault-delete-confirm-error');
    expect(errAlert.textContent).toContain('active references');
    fireEvent.click(screen.getByTestId('vault-delete-confirm-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('vault-delete-confirm')).not.toBeInTheDocument();
    });

    // Store new credential -> secret text never appears in DOM
    const secretVal = 'SuperSecretTestVaultPW_999!';
    fireEvent.change(screen.getByTestId('vault-label-input'), {
      target: { value: 'New Test Node' },
    });
    fireEvent.change(screen.getByTestId('vault-secret-input'), {
      target: { value: secretVal },
    });
    fireEvent.click(screen.getByTestId('vault-store-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('vault-status-alert').textContent).toContain('vault://ssh/');
    });
    expect(document.body.textContent).not.toContain(secretVal);
  });
});
