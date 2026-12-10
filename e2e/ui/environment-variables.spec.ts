import { expect, test } from '../fixtures.js';
import { applicationHref, createPublicApplication } from './pages/application.js';
import { environmentVariableField, environmentVariableRow, expectEnvironmentToast } from './pages/environment-variables.js';
import { modal } from './pages/modal.js';

type EnvironmentVariable = { key: string; value?: string; is_preview: boolean; is_literal: boolean; comment: string | null };

/**
 * The shared environment variable screen of task U-09: the list, the add and
 * edit dialogs, the developer view, the delete confirmation, and the secret
 * manager card. It runs on PHP and Go.
 */
test('the environment variable screen adds, edits, bulk-saves and deletes a variable', async ({ page, api, newProject }) => {
    test.setTimeout(3 * 60_000);
    const root = await api.root();
    const project = await newProject('ui-environment-variables');
    const [environment] = (await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`)).body;

    const application = await test.step('create a public Git application', () =>
        createPublicApplication(page, project.uuid, environment.uuid, 'https://github.com/coollabsio/coolify-examples'));

    const variables = async (): Promise<EnvironmentVariable[]> =>
        (await root.get<EnvironmentVariable[]>(`applications/${application.applicationUuid}/envs`)).body;

    await test.step('the environment variables screen opens from the sidebar', async () => {
        await page.goto(applicationHref(application, '/environment-variables'));
        await expect(page.getByRole('main').getByRole('heading', { name: 'Environment variables' }).first()).toBeVisible();
        await expect(page.getByRole('main').getByRole('heading', { name: 'Secret manager', exact: true })).toBeVisible();
    });

    await test.step('Add writes a variable and the API reads it back', async () => {
        await page.getByRole('main').getByRole('button', { name: 'Add', exact: true }).click();
        const dialog = modal(page, 'New Environment Variable');
        await environmentVariableField(dialog, 'Name').fill('API_URL');
        await environmentVariableField(dialog, 'Comment').fill('The public API');
        await environmentVariableField(dialog, 'Value').fill('https://api.example.com');
        await dialog.getByRole('button', { name: 'Add variable', exact: true }).click();

        await expectEnvironmentToast(page, 'Environment variable added');
        await expect(environmentVariableRow(page, 'API_URL')).toBeVisible();

        const stored = (await variables()).find((variable) => variable.key === 'API_URL' && !variable.is_preview);
        expect(stored?.value).toBe('https://api.example.com');
        expect(stored?.comment).toBe('The public API');
    });

    await test.step('the edit dialog updates the value', async () => {
        await environmentVariableRow(page, 'API_URL').getByRole('button', { name: 'Edit environment variable', exact: true }).click();
        const dialog = modal(page, 'Edit environment variable');
        await dialog.getByLabel('Value', { exact: true }).fill('https://api2.example.com');
        await dialog.getByRole('button', { name: 'Update variable', exact: true }).click();

        await expectEnvironmentToast(page, 'Environment variable updated');
        await expect(dialog).toBeHidden();

        const stored = (await variables()).find((variable) => variable.key === 'API_URL' && !variable.is_preview);
        expect(stored?.value).toBe('https://api2.example.com');
    });

    await test.step('the developer view saves the pasted variables', async () => {
        await page.getByRole('main').getByRole('button', { name: 'Developer view', exact: true }).click();
        await expect(page.getByRole('button', { name: 'Normal view', exact: true })).toBeVisible();

        await page.getByLabel('Production', { exact: true }).fill('API_URL=https://api2.example.com\nBULK_KEY=bulk-value');
        await page.getByRole('button', { name: 'Save changes', exact: true }).click();
        await expectEnvironmentToast(page, 'Environment variables updated');

        const stored = await variables();
        expect(stored.some((variable) => variable.key === 'BULK_KEY' && variable.value === 'bulk-value')).toBe(true);
    });

    await test.step('search narrows the table to the matching row', async () => {
        await page.getByRole('button', { name: 'Normal view', exact: true }).click();
        await page.getByPlaceholder('Search environment variables').fill('BULK');
        await expect(environmentVariableRow(page, 'BULK_KEY')).toBeVisible();
        await expect(environmentVariableRow(page, 'API_URL')).toBeHidden();
    });

    await test.step('Delete removes the variable after the name confirmation', async () => {
        await page.getByPlaceholder('Search environment variables').fill('');
        await environmentVariableRow(page, 'BULK_KEY').getByRole('button', { name: 'Edit environment variable', exact: true }).click();
        const edit = modal(page, 'Edit environment variable');
        await edit.getByRole('button', { name: 'Delete', exact: true }).click();

        const confirm = modal(page, 'Confirm Environment Variable Deletion?');
        await confirm.getByLabel('Environment Variable Name', { exact: true }).fill('BULK_KEY');
        await confirm.getByRole('button', { name: 'Permanently Delete', exact: true }).click();
        await expectEnvironmentToast(page, 'deleted successfully');

        await expect(environmentVariableRow(page, 'BULK_KEY')).toBeHidden();
        const stored = await variables();
        expect(stored.some((variable) => variable.key === 'BULK_KEY' && !variable.is_preview)).toBe(false);
    });
});
