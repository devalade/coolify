import { expect, test } from '../fixtures.js';
import {
    applicationField,
    applicationFromUrl,
    applicationHeading,
    applicationHref,
    applicationOption,
    applicationSection,
    chooseApplicationOption,
    createPublicApplication,
    saveApplication,
} from './pages/application.js';

type Application = {
    uuid: string;
    name: string;
    build_pack: string;
    git_branch: string;
    settings: { is_gzip_enabled: boolean; stop_grace_period: number | null; is_static: boolean };
};

/**
 * The application screens of task U-04: the general settings with the build
 * fields, the source, and the advanced settings. It runs on PHP and Go.
 */
test('the general, source, and advanced screens save and the API agrees', async ({ page, api, newProject, name }) => {
    test.setTimeout(3 * 60_000);
    const root = await api.root();
    const project = await newProject('ui-application');
    const [environment] = (await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`)).body;
    const renamed = name('ui-app-renamed');

    const application = await test.step('create a public Git application in the wizard', () =>
        createPublicApplication(page, project.uuid, environment.uuid, 'https://github.com/coollabsio/coolify-examples'));

    await test.step('the wizard opens the application it created', async () => {
        const opened = await applicationFromUrl(page);
        expect(opened.applicationUuid).toBe(application.applicationUuid);
        await expect(applicationHeading(page)).toBeVisible();
        await expect(applicationSection(page, 'General')).toHaveAttribute('aria-current', 'page');
    });

    await test.step('the general screen saves the name and the build strategy', async () => {
        await applicationField(page, 'Name').fill(renamed);
        await chooseApplicationOption(page, 'Build strategy', 'Static');
        await saveApplication(page);

        await page.reload();
        await expect(applicationHeading(page)).toHaveText(renamed);
        await expect(applicationOption(page, 'Build strategy')).toContainText('Static');

        const stored = await root.get<Application>(`applications/${application.applicationUuid}`);
        expect(stored.body.name).toBe(renamed);
        expect(stored.body.build_pack).toBe('static');
        expect(stored.body.settings.is_static).toBe(true);
    });

    await test.step('the source screen saves the branch', async () => {
        await page.goto(applicationHref(application, '/source'));
        await applicationField(page, 'Branch').fill('release');
        await saveApplication(page);

        const stored = await root.get<Application>(`applications/${application.applicationUuid}`);
        expect(stored.body.git_branch).toBe('release');
    });

    await test.step('the advanced screen saves the proxy and the container settings', async () => {
        await page.goto(applicationHref(application, '/advanced'));
        await chooseApplicationOption(page, 'Gzip compression', 'Disabled');
        await applicationField(page, 'Stop grace period (seconds)').fill('45');
        await saveApplication(page);

        await page.reload();
        await expect(applicationOption(page, 'Gzip compression')).toContainText('Disabled');

        const stored = await root.get<Application>(`applications/${application.applicationUuid}`);
        expect(stored.body.settings.is_gzip_enabled).toBe(false);
        expect(stored.body.settings.stop_grace_period).toBe(45);
    });

    await test.step('the new-resource wizard offers the private Git sources', async () => {
        await page.goto(`/project/${project.uuid}/environment/${environment.uuid}/new`);
        for (const type of [
            'Private Git Repository (with Deploy Key)',
            'Git Repository (with GitHub App)',
            'Git Repository (with GitLab App)',
            'Git Repository (with Gitea / Forgejo App)',
        ]) {
            await expect(page.getByRole('button', { name: `Configure ${type}`, exact: true })).toBeVisible();
        }
    });
});
