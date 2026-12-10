import { expect, test } from '../fixtures.js';
import { dashboardHeading, dashboardServer, openDashboard } from './pages/dashboard.js';
import { dismissPopups } from './pages/popups.js';

/**
 * The dashboard, fleet metrics and analytics screens of task U-01. The specs
 * use only the browser and the seeded instance, so they run unchanged against
 * the PHP app and the Go app.
 */

test.describe('dashboard content', () => {
    test('the dashboard frames the team projects and servers', async ({ page }) => {
        await dismissPopups(page);
        await openDashboard(page);

        await expect(dashboardHeading(page, 'Projects')).toBeVisible();
        await expect(dashboardHeading(page, 'Servers')).toBeVisible();
        await expect(dashboardServer(page, 'localhost')).toBeVisible();
        await expect(page.getByRole('button', { name: /Sort by project/i })).toBeVisible();
        await expect(page.getByRole('button', { name: /Sort by server/i })).toBeVisible();
    });

    test('the view toggle switches the projects between the table and the cards', async ({ page }) => {
        await dismissPopups(page);
        await openDashboard(page);

        const projects = page.locator('section').filter({ has: dashboardHeading(page, 'Projects') }).first();
        await projects.getByRole('button', { name: 'Grid view' }).first().click();
        await expect(projects.getByRole('button', { name: 'Table view' }).first()).toBeVisible();

        await projects.getByRole('button', { name: 'Table view' }).first().click();
        await expect(projects.getByRole('button', { name: 'Grid view' }).first()).toBeVisible();
        await expect(page.getByRole('link', { name: /Canvas/ }).first()).toBeVisible();
    });
});

test.describe('fleet metrics', () => {
    test('the metrics page opens on the empty state without metrics servers', async ({ page }) => {
        await page.goto('/metrics');

        await expect(page.getByRole('heading', { name: 'Metrics', exact: true })).toBeVisible();
        await expect(page.getByText('No server metrics yet')).toBeVisible();
        await expect(page.getByRole('link', { name: 'View servers' })).toBeVisible();
    });
});

test.describe('analytics', () => {
    test('the analytics page opens on the not-enabled state', async ({ page }) => {
        await page.goto('/analytics');

        await expect(page.getByRole('heading', { name: 'Analytics', exact: true })).toBeVisible();
        await expect(page.getByText('Traffic analytics is not enabled')).toBeVisible();
    });
});
