import { expect, type Locator, type Page } from '@playwright/test';

/** The UUIDs in the URL of a resource screen. */
export type ResourcePage = { projectUuid: string; environmentUuid: string; resourceUuid: string };

export const applicationPath = (page: ResourcePage, section = ''): string =>
    `/project/${page.projectUuid}/environment/${page.environmentUuid}/application/${page.resourceUuid}${section}`;

export const databasePath = (page: ResourcePage, section = ''): string =>
    `/project/${page.projectUuid}/environment/${page.environmentUuid}/database/${page.resourceUuid}${section}`;

/**
 * Opens the add-volume form of the persistent storage screen. PHP keeps the
 * form in a modal behind an "Add mount" menu; Go puts it in a disclosure below
 * the volumes.
 */
export async function openVolumeForm(page: Page): Promise<Locator> {
    const addMount = page.getByRole('button', { name: 'Add mount', exact: true });
    if ((await addMount.count()) > 0) {
        await addMount.click();
        await page.getByRole('menuitem', { name: 'Volume mount', exact: true }).click();
    } else {
        await page.getByText('Add a volume', { exact: true }).click();
    }

    const form = page
        .locator('form')
        .filter({ has: page.getByRole('button', { name: 'Add volume', exact: true }) })
        .first();
    await expect(form).toBeVisible();

    return form;
}

/** Adds a named volume and returns the name that Coolify stored. */
export async function addVolume(page: Page, name: string, mountPath: string): Promise<string> {
    const form = await openVolumeForm(page);
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel(/^(Destination Path|Mount path)$/).fill(mountPath);
    await form.getByRole('button', { name: 'Add volume', exact: true }).click();

    return name;
}

/** The volume row of the screen that shows the name. */
export const volumeRow = (page: Page, name: string): Locator => page.getByRole('main').getByDisplayValue(name, { exact: true });

/**
 * Enables maintenance mode. PHP asks for confirmation in a dialog; Go saves
 * the change directly.
 */
export async function enableMaintenance(page: Page): Promise<void> {
    const buttons = page.getByRole('button', { name: 'Enable maintenance', exact: true });
    await buttons.first().click();
    // PHP opens a confirmation dialog with its own button of the same name; Go saves at once.
    if ((await buttons.count()) > 1) {
        await buttons.last().click();
    }
    await expect(page.getByRole('status').filter({ hasText: 'Maintenance mode enabled.' })).toBeVisible();
}
