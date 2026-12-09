import { expect, test } from '../fixtures.js';
import { env } from '../lib/env.js';
import { dashboardHeading, dashboardServer, openDashboard } from './pages/dashboard.js';
import { dismissPopups } from './pages/popups.js';

/**
 * The app shell of task U-00: the navbar frame every signed-in page renders,
 * the team switcher, the account menu and the command palette. The dashboard
 * content itself is U-01; this spec only checks the chrome around it.
 */

test.describe('app shell', () => {
    test('the navbar frames the dashboard with the team and its resources', async ({ page }) => {
        await dismissPopups(page);
        await openDashboard(page);

        await expect(page.getByRole('main')).toBeVisible();
        await expect(dashboardHeading(page, 'Projects')).toBeVisible();
        await expect(dashboardHeading(page, 'Servers')).toBeVisible();
        await expect(dashboardServer(page, 'localhost')).toBeVisible();
        await expect(page.getByTitle('Switch team').filter({ visible: true })).toContainText(env.rootTeamName);
    });

    test('the account menu offers the account pages without leaving the page', async ({ page }) => {
        await dismissPopups(page);
        await openDashboard(page);

        const account = page.getByRole('button', { name: /^Account menu for / }).filter({ visible: true });
        await account.click();

        await expect(page.getByRole('link', { name: 'Profile' }).filter({ visible: true })).toBeVisible();
        await expect(page.getByRole('link', { name: 'Documentation' }).filter({ visible: true })).toBeVisible();
        await expect(page.getByRole('button', { name: /What's New/ }).filter({ visible: true })).toBeVisible();

        await page.keyboard.press('Escape');
        await expect(page.getByRole('link', { name: 'Profile' }).filter({ visible: true })).toBeHidden();
    });

    test('the search palette opens from the keyboard and finds a server', async ({ page }) => {
        await dismissPopups(page);
        await openDashboard(page);
        await expect(dashboardHeading(page, 'Servers')).toBeVisible();

        await page.keyboard.press('/');
        const dialog = page.getByRole('dialog', { name: 'Search' });
        await expect(dialog).toBeVisible();

        await dialog.getByRole('textbox').first().fill('localhost');
        await expect(dialog.getByText(/localhost/).first()).toBeVisible({ timeout: 15_000 });
    });
});
