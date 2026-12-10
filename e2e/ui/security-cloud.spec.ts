import { expect, test } from '../fixtures.js';
import { modal } from './pages/modal.js';

/**
 * Keys & Tokens: the Cloud Tokens and Cloud-Init Scripts pages. The token
 * journey stops at the provider check, because a token the provider accepts
 * needs a real provider account; the refusal is what both stacks show.
 */
test('a cloud-init script is created, renamed, and deleted from its page', async ({ page, name }) => {
    const first = name('cloud-init');
    const renamed = name('cloud-init-renamed');

    await page.goto('/security/cloud-init-scripts');
    await expect(page.getByRole('heading', { name: 'Cloud-init scripts', exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'New script', exact: true }).click();
    const create = modal(page, 'New Cloud-Init Script');
    await create.getByLabel('Script name', { exact: true }).fill(first);
    await create.getByLabel('Script content', { exact: true }).fill('#!/bin/bash\necho hello');
    await create.getByRole('button', { name: 'Create script', exact: true }).click();
    await expect(page.getByText(first, { exact: true })).toBeVisible();

    await page.getByRole('button', { name: `Edit ${first}`, exact: true }).click();
    const edit = modal(page, 'Edit Cloud-Init Script');
    await edit.getByLabel('Script name', { exact: true }).fill(renamed);
    await edit.getByRole('button', { name: 'Save changes', exact: true }).click();
    await expect(page.getByText(renamed, { exact: true })).toBeVisible();
    await expect(page.getByText(first, { exact: true })).toBeHidden();

    await page.getByRole('button', { name: `Edit ${renamed}`, exact: true }).click();
    await modal(page, 'Edit Cloud-Init Script').getByRole('button', { name: 'Delete', exact: true }).click();
    const deletion = modal(page, 'Confirm Script Deletion?');
    await deletion.getByRole('textbox').fill(renamed);
    await deletion.getByRole('button', { name: 'Delete script', exact: true }).click();
    await expect(deletion).toBeHidden();
    await expect(page.getByText(renamed, { exact: true })).toBeHidden();
});

test('the cloud tokens page refuses a token the provider rejects', async ({ page, name }) => {
    const tokenName = name('cloud-token');

    await page.goto('/security/cloud-tokens');
    await expect(page.getByRole('heading', { name: 'Cloud tokens', exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'New token', exact: true }).click();
    const form = modal(page, 'New Cloud Token');
    await form.getByLabel('Token name', { exact: true }).fill(tokenName);
    await form.getByLabel('API token', { exact: true }).fill('u17b-invalid-token');
    await form.getByRole('button', { name: 'Validate and add', exact: true }).click();

    await expect(page.getByText('Invalid API token. Please check your token and try again.', { exact: true })).toBeVisible();

    await page.goto('/security/cloud-tokens');
    await expect(page.getByText(tokenName, { exact: true })).toBeHidden();
});
