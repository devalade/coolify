import { expect, type Locator, type Page } from '@playwright/test';

/** The UUIDs in the URL of an application page. */
export type ApplicationPage = { projectUuid: string; environmentUuid: string; applicationUuid: string };

const APPLICATION_URL = /\/project\/([^/]+)\/environment\/([^/]+)\/application\/([^/?#]+)/;

export const applicationHeading = (page: Page): Locator => page.getByRole('main').getByRole('heading', { level: 1 });

/** The link of an application section in the settings sidebar. */
export const applicationSection = (page: Page, label: string): Locator =>
    page.getByRole('main').getByRole('navigation', { name: 'Application sections' }).getByRole('link', { name: label, exact: true });

/** A field of an application settings page, by its label. */
export const applicationField = (page: Page, label: string): Locator => page.getByRole('main').getByLabel(label, { exact: true });

/** Opens a listbox by its label and picks one option. */
export async function chooseApplicationOption(page: Page, label: string, option: string): Promise<void> {
    await page.getByRole('main').getByRole('button', { name: label, exact: true }).click();
    await page.getByRole('option', { name: option, exact: true }).click();
}

/** The value that a listbox trigger shows. */
export const applicationOption = (page: Page, label: string): Locator =>
    page.getByRole('main').getByRole('button', { name: label, exact: true });

/**
 * Saves a settings page. The Go pages have one "Save changes" button; the PHP
 * pages save listboxes and number fields as they change, so the button is
 * absent and the toast already follows the change.
 */
export async function saveApplication(page: Page): Promise<void> {
    const save = page.getByRole('button', { name: 'Save changes', exact: true });
    try {
        await save.first().click({ timeout: 3000 });
    } catch {
        // This stack saved the change on its own.
    }
    await expect(
        page.getByRole('status').filter({ hasText: /Application settings updated|Application source updated|Settings saved/ }),
    ).toBeVisible({ timeout: 20_000 });
}

/** The URL parts of the application page that is open. */
export async function applicationFromUrl(page: Page): Promise<ApplicationPage> {
    await expect(page).toHaveURL(APPLICATION_URL);
    const [, projectUuid, environmentUuid, applicationUuid] = page.url().match(APPLICATION_URL)!;
    return { projectUuid, environmentUuid, applicationUuid };
}

/**
 * Environment > New resource > Public Git Repository, through the server and
 * destination steps, then the create form. The page opens the application it
 * created.
 */
export async function createPublicApplication(
    page: Page,
    projectUuid: string,
    environmentUuid: string,
    repository: string,
): Promise<ApplicationPage> {
    await page.goto(`/project/${projectUuid}/environment/${environmentUuid}/new`);
    await page.getByRole('button', { name: 'Configure Public Git Repository', exact: true }).click();

    if (await page.getByRole('main').getByRole('heading', { name: 'Select a server' }).isVisible()) {
        await page.getByRole('main').getByRole('button').filter({ hasText: 'Usable' }).first().click();
    }
    if (await page.getByRole('main').getByRole('heading', { name: 'Select a destination' }).isVisible()) {
        await page.getByRole('main').locator('form button[type=submit]').first().click();
    }

    await applicationField(page, 'Repository').fill(repository);
    await applicationField(page, 'Branch').fill('main');
    await applicationField(page, 'Port').fill('3000');
    await page.getByRole('button', { name: 'Create application', exact: true }).click();

    return applicationFromUrl(page);
}

/** The application settings URL of a page. */
export function applicationHref(application: ApplicationPage, section = ''): string {
    return `/project/${application.projectUuid}/environment/${application.environmentUuid}/application/${application.applicationUuid}${section}`;
}
