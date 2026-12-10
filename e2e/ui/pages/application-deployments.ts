import { expect, type Locator, type Page } from '@playwright/test';

import { applicationField, applicationHref, type ApplicationPage } from './application.js';

/** The deployment history and the screens that U-05 ports. */
export const deploymentsSection = (page: Page): Locator =>
    page.getByRole('main').getByRole('navigation', { name: 'Application sections' }).getByRole('link', { name: 'Deployment Logs', exact: true });

/** The deployment history link of the sidebar. */
export async function openDeploymentHistory(page: Page, application: ApplicationPage): Promise<void> {
    await page.goto(applicationHref(application, '/deployment'));
    await expect(page.getByText('Deployment history').first()).toBeVisible();
}

/** The logs page of one deployment. */
export async function openDeploymentLogs(page: Page, application: ApplicationPage, deploymentUUID: string): Promise<void> {
    await page.goto(`${applicationHref(application, '/deployment')}/${deploymentUUID}`);
    await expect(
        page
            .getByRole('main')
            .getByText(/In progress|Queued|Success|Failed|Cancelled/)
            .first(),
    ).toBeVisible();
}

/** The preview deployments screen. */
export async function openPreviews(page: Page, application: ApplicationPage): Promise<void> {
    await page.goto(applicationHref(application, '/preview-deployments'));
    await expect(page.getByText('Preview URL template').first()).toBeVisible();
}

/** The rollback screen. */
export async function openRollback(page: Page, application: ApplicationPage): Promise<void> {
    await page.goto(applicationHref(application, '/rollback'));
    await expect(page.getByText('Rollback images').first()).toBeVisible();
}

/**
 * Saves a screen. The Go screens name the button, while the PHP Livewire screen
 * saves through the unsaved-changes bar.
 */
export async function saveScreen(page: Page, goButton: string, toast: RegExp): Promise<void> {
    const named = page.getByRole('button', { name: goButton, exact: true });
    try {
        await named.first().click({ timeout: 2000 });
    } catch {
        await page.getByRole('button', { name: /^Save changes/ }).first().click();
    }
    await expect(page.getByRole('status').filter({ hasText: toast })).toBeVisible({ timeout: 20_000 });
}

/** The images-to-keep field of the rollback screen. */
export const imagesToKeepField = (page: Page): Locator => applicationField(page, 'Images to keep');
