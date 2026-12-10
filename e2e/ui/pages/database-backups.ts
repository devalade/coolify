import { expect, type Locator, type Page } from '@playwright/test';

/** The IDs in the URL of a database backups page. */
export type DatabaseLocation = { projectUuid: string; environmentUuid: string; databaseUuid: string };

export function databaseBackupsPath(location: DatabaseLocation): string {
    return `/project/${location.projectUuid}/environment/${location.environmentUuid}/database/${location.databaseUuid}/backups`;
}

export async function openDatabaseBackups(page: Page, location: DatabaseLocation): Promise<void> {
    await page.goto(databaseBackupsPath(location));
    await expect(page.getByRole('heading', { name: 'Database backups' })).toBeVisible();
}

/** The button that opens the new-schedule form (a modal on PHP, an inline card on Go). */
export function backupAddButton(page: Page): Locator {
    return page.getByRole('button', { name: /^\+ Add$|^Add schedule$|^New Scheduled Backup$/ }).first();
}

/** A labelled field of the schedule editor. */
export function backupField(page: Page, label: string): Locator {
    return page.getByLabel(label, { exact: true }).last();
}

/** The schedule editor, in its modal or its section. */
export function backupScheduleModal(page: Page): Locator {
    return page.getByText('Edit backup schedule', { exact: true }).first();
}

/** A row of the schedule table. */
export function backupRow(page: Page, frequency: string): Locator {
    return page.getByRole('main').getByText(frequency, { exact: true }).first();
}

export async function saveBackup(page: Page): Promise<void> {
    await page.getByRole('button', { name: /^Save( changes)?$/ }).last().click();
}

/** The toast that a saved schedule shows. */
export function backupSavedToast(page: Page): Locator {
    return page.getByRole('status').filter({ hasText: 'Backup updated successfully.' });
}
