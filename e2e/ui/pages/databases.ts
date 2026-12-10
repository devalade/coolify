import { expect, type Locator, type Page } from '@playwright/test';

/** The IDs in the URL of a database settings page. */
export type DatabaseLocation = { projectUuid: string; environmentUuid: string; databaseUuid: string };

/** The settings page of one database, at the path that PHP and Go share. */
export function databasePath(location: DatabaseLocation): string {
    return `/project/${location.projectUuid}/environment/${location.environmentUuid}/database/${location.databaseUuid}`;
}

export async function openDatabaseSettings(page: Page, location: DatabaseLocation): Promise<void> {
    await page.goto(databasePath(location));
    await expect(databaseField(page, 'Image')).toBeVisible();
}

/** A labelled field of the settings form. */
export function databaseField(page: Page, label: string): Locator {
    return page.getByRole('main').getByLabel(label, { exact: true });
}

/** Clicks the save button of the unsaved-changes bar. The bar appears once a field differs. */
export async function saveDatabaseChanges(page: Page): Promise<void> {
    await page.getByRole('button', { name: /^Save changes/ }).click();
}

/** The toast that a saved database shows. */
export function databaseSavedToast(page: Page): Locator {
    return page.getByRole('status').filter({ hasText: 'Database updated.' });
}

/** The settings sidebar of the database page. */
export const databaseSettingsNav = (page: Page) => page.getByRole('navigation', { name: 'Database settings' });

/** The General entry of the settings sidebar. */
export const databaseSettingsNavItem = (page: Page) => databaseSettingsNav(page).getByRole('link', { name: 'General', exact: true });

/** The inline error that a rejected save shows. */
export const databaseErrorText = (page: Page) => page.getByText(/The Name field is required/i);
