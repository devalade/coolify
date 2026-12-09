import { expect, test } from '../fixtures.js';
import type { Page } from '@playwright/test';
import { env } from '../lib/env.js';
import { openDashboard } from './pages/dashboard.js';
import { pageHeading } from './pages/projects.js';
import { switchTeam } from './pages/team-switcher.js';

/**
 * The team switch journey of task U0-06: the team a user picks in the navbar
 * becomes the team of the session, and a direct link to a record of another
 * team the user belongs to opens the page and moves the session to that team.
 *
 * The setup project creates the second team (`otherTeam`) and a root token of
 * it; this spec only uses the UI and that token.
 */

const switcher = (page: Page) => page.getByTitle('Switch team').filter({ visible: true });

test.describe('team switch', () => {
    test('the team chosen in the navbar stays the session team after a reload', async ({ page, suite }) => {
        await switchTeam(page, suite.otherTeam.name);
        await expect(switcher(page)).toContainText(suite.otherTeam.name);

        await openDashboard(page);
        await expect(switcher(page)).toContainText(suite.otherTeam.name);

        await switchTeam(page, env.rootTeamName);
        await openDashboard(page);
        await expect(switcher(page)).toContainText(env.rootTeamName);
    });

    test('a direct link to a project of another team opens it and switches the team', async ({ page, api, suite, name }) => {
        const other = await api.as(suite.tokens.otherTeamRoot);
        const projectName = name('team-switch-project');
        const created = await other.post<{ uuid: string }>('projects', { data: { name: projectName } });
        expect(created.status, JSON.stringify(created.body)).toBe(201);

        try {
            // The session works in the root team before the link is opened.
            await switchTeam(page, env.rootTeamName);

            await page.goto(`/project/${created.body.uuid}`);

            await expect(page).toHaveURL(new RegExp(`/project/${created.body.uuid}$`));
            await expect(pageHeading(page)).toHaveText(projectName);
            // SwitchToResourceTeam moved the session to the team of the project.
            await expect(switcher(page)).toContainText(suite.otherTeam.name);
        } finally {
            await other.delete(`projects/${created.body.uuid}`);
        }
    });
});
