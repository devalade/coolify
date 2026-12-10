import { expect, type Locator, type Page } from '@playwright/test';

/** The row of an environment variable, found by the key it shows. */
export const environmentVariableRow = (page: Page, key: string): Locator =>
    page.locator(`[data-env-key="${key}"]`);

/** The field of the add or edit dialog, by its label. */
export const environmentVariableField = (scope: Locator, label: string): Locator =>
    scope.getByLabel(label, { exact: true });

/** The toast of an environment variable action. */
export async function expectEnvironmentToast(page: Page, message: string | RegExp): Promise<void> {
    await expect(page.getByRole('status').filter({ hasText: message })).toBeVisible({ timeout: 20_000 });
}
