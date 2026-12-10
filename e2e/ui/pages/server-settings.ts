import { expect, type Locator, type Page } from '@playwright/test';
import { modal } from './modal.js';

/** The heading of a settings section of a server page, such as "Private key". */
export const section = (page: Page, title: string): Locator => page.getByRole('main').getByText(title, { exact: true }).first();

/** Server page > CA Certificate > Regenerate. Goes through the confirmation modal. */
export async function regenerateCaCertificate(page: Page): Promise<void> {
    await page.getByRole('button', { name: 'Regenerate', exact: true }).click();
    const dialog = modal(page, 'Confirm Regenerate Certificate?');
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('CA Certificate Path', { exact: true }).fill('/data/coolify/ssl/coolify-ca.crt');
    await dialog.getByRole('button', { name: 'Regenerate Certificate', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('status').filter({ hasText: 'CA Certificate regenerated successfully.' })).toBeVisible({
        timeout: 60_000,
    });
}

/** Shows the certificate editor and returns it. */
export async function showCertificate(page: Page): Promise<Locator> {
    const show = page.getByRole('button', { name: 'Show certificate', exact: true });
    if (await show.isVisible()) {
        await show.click();
    }
    const editor = page.getByLabel('PEM certificate', { exact: true });
    await expect(editor).toBeVisible();
    return editor;
}

/** The server row of the list whose text contains the server name. */
export const serverRow = (page: Page, name: string): Locator =>
    page.getByRole('main').getByRole('link').filter({ hasText: name }).first();
