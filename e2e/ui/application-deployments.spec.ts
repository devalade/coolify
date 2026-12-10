import { expect, test } from '../fixtures.js';
import { applicationHref, createPublicApplication } from './pages/application.js';
import {
    imagesToKeepField,
    openDeploymentHistory,
    openDeploymentLogs,
    openPreviews,
    openRollback,
    saveScreen,
} from './pages/application-deployments.js';

type Application = {
    uuid: string;
    settings: { is_preview_deployments_enabled: boolean; docker_images_to_keep: number };
};

type DeployResponse = { deployments: { deployment_uuid?: string; message: string }[] };
type Deployment = { deployment_uuid: string; status: string };

/**
 * The application screens of task U-05: the deployment history with one
 * deployment and its logs, the preview deployments, and the rollback images.
 * It runs on PHP and Go.
 */
test('the deployment, preview, and rollback screens', async ({ page, api, newProject, name }) => {
    test.setTimeout(5 * 60_000);
    const root = await api.root();
    const project = await newProject('ui-application-deployments');
    const [environment] = (await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`)).body;

    const application = await test.step('create a public Git application in the wizard', () =>
        createPublicApplication(page, project.uuid, environment.uuid, 'https://github.com/coollabsio/coolify-examples'),
    );

    await test.step('the deployment history lists the queued deployment', async () => {
        const deploy = await api.withAbility('deploy');
        const triggered = await deploy.post<DeployResponse>('deploy', { params: { uuid: application.applicationUuid } });
        expect(triggered.status).toBe(200);
        const uuid = triggered.body.deployments[0]?.deployment_uuid;
        expect(uuid).toEqual(expect.any(String));

        await openDeploymentHistory(page, application);
        await expect(
            page
                .getByRole('main')
                .getByText(/Queued|In progress|Success|Failed|Cancelled/)
                .first(),
        ).toBeVisible();

        await openDeploymentLogs(page, application, uuid!);

        // The history screen is the gate here, so the deployment this step queued
        // is cancelled instead of building the example repository on CI.
        expect([200, 400]).toContain((await deploy.post(`deployments/${uuid}/cancel`)).status);
    });

    await test.step('the preview screen enables pull request deployments', async () => {
        await openPreviews(page, application);
        const enable = page.getByRole('button', { name: 'Enable preview deployments', exact: true });
        if (await enable.isVisible()) {
            await enable.click();
            await expect(page.getByRole('button', { name: 'Disable preview deployments', exact: true })).toBeVisible();
        }

        const stored = await root.get<Application>(`applications/${application.applicationUuid}`);
        expect(stored.body.settings.is_preview_deployments_enabled).toBe(true);
    });

    await test.step('the preview URL template saves', async () => {
        await page.getByLabel('URL template').fill('{{pr_id}}-preview.{{domain}}');
        await saveScreen(page, 'Save template', /Preview url template updated/);
    });

    await test.step('the rollback screen keeps four images', async () => {
        await openRollback(page, application);
        await imagesToKeepField(page).fill('4');
        await saveScreen(page, 'Save', /Settings saved/);

        const stored = await root.get<Application>(`applications/${application.applicationUuid}`);
        expect(stored.body.settings.docker_images_to_keep).toBe(4);

        await page.goto(applicationHref(application, '/deployment'));
    });
});
