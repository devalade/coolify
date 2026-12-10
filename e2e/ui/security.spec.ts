import { expect, test } from '../fixtures.js';
import { createApiToken, findApiTokens } from './pages/api-tokens.js';
import { confirmInModal, modal } from './pages/modal.js';

/**
 * Keys & Tokens. The token create and revoke journey of accounts.spec.ts stays
 * the API contract test; this suite covers the rest of the page: pausing,
 * rolling, and the private key and integration token screens.
 */
test('an issued API token can be paused, resumed, rolled, and revoked from its row', async ({ page, name }) => {
    const description = name('security-token');
    await createApiToken(page, { description, permissions: ['read'] });

    await findApiTokens(page, description);
    const row = page.getByRole('row').filter({ hasText: description });
    await expect(row).toBeVisible();

    await row.getByRole('button', { name: `Actions for ${description}`, exact: true }).click();
    await page.getByRole('menuitem', { name: 'Pause', exact: true }).filter({ visible: true }).click();
    await expect(row.getByText('Paused', { exact: true })).toBeVisible();

    await row.getByRole('button', { name: `Actions for ${description}`, exact: true }).click();
    await page.getByRole('menuitem', { name: 'Resume', exact: true }).filter({ visible: true }).click();
    await expect(row.getByText('Paused', { exact: true })).toBeHidden();

    await row.getByRole('button', { name: `Actions for ${description}`, exact: true }).click();
    await page.getByRole('menuitem', { name: 'Roll', exact: true }).filter({ visible: true }).click();
    await confirmInModal(page, 'Roll API Token?', {
        text: { label: 'Token description', value: description },
        button: 'Roll token',
    });

    const issued = modal(page, 'Copy your token');
    await expect(issued.getByRole('textbox')).toHaveValue(/\S/);
    const rolled = await issued.getByRole('textbox').inputValue();
    expect(rolled.split('|').pop()).not.toBe('');
    await issued.getByRole('button', { name: 'Done', exact: true }).click();

    await row.getByRole('button', { name: `Actions for ${description}`, exact: true }).click();
    await page.getByRole('menuitem', { name: 'Revoke', exact: true }).filter({ visible: true }).click();
    await confirmInModal(page, 'Confirm API Token Revocation?', {
        text: { label: 'Token description', value: description },
        button: 'Revoke token',
    });
    await expect(page.getByText(description, { exact: true })).toBeHidden();
});

test('a private key is generated from the page', async ({ page }) => {
    await page.goto('/security/private-key');

    const unused = page.getByText('Unused', { exact: true });
    const before = await unused.count();

    await page.getByRole('button', { name: 'New private key', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Generate ED25519', exact: true }).filter({ visible: true }).click();

    await expect(page.getByText('Private key generated successfully.', { exact: true })).toBeVisible();
    await expect(unused).toHaveCount(before + 1);
});

test('the integration token page offers the four providers', async ({ page }) => {
    await page.goto('/security/integration-tokens');

    await expect(page.getByRole('heading', { name: 'Integration tokens', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'New token', exact: true }).click();

    const form = modal(page, 'New Integration Token');
    const provider = form.getByLabel('Provider', { exact: true });
    await expect(provider.locator('option')).toHaveCount(4);
    for (const name of ['Cloudflare', 'Doppler', 'Infisical', 'HashiCorp Vault']) {
        await expect(provider.locator('option', { hasText: name })).toHaveCount(1);
    }
    await form.getByRole('button', { name: 'Cancel', exact: true }).click();
});
