import { expect, test, type ApiClient } from '../fixtures.js';
import { createPublicApplication } from './pages/application.js';
import { addVolume, applicationPath, databasePath, enableMaintenance, volumeRow } from './pages/storages.js';

type Server = { uuid: string; name: string; is_coolify_host: boolean };
type Storages = { persistent_storages: { name: string; mount_path: string }[]; file_storages: unknown[] };

/**
 * The shared storage and maintenance screens of task U-10. It runs unchanged
 * against PHP and Go: it adds a volume on an application and a standalone
 * database, and turns maintenance mode on.
 */
test('the storage and maintenance screens save and the API agrees', async ({ page, api, newProject, name }) => {
    test.setTimeout(3 * 60_000);
    const root = await api.root();
    const project = await newProject('ui-shared');
    const [environment] = (await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`)).body;
    const volumeName = name('logs');

    const application = await test.step('create a public Git application in the wizard', () =>
        createPublicApplication(page, project.uuid, environment.uuid, 'https://github.com/coollabsio/coolify-examples'));

    const applicationPage = {
        projectUuid: application.projectUuid,
        environmentUuid: application.environmentUuid,
        resourceUuid: application.applicationUuid,
    };
    const storages = `${applicationPath(applicationPage)}/persistent-storage`;

    await test.step('the persistent storage screen adds a volume', async () => {
        await page.goto(storages);
        await expect(page.getByRole('main').getByRole('heading', { name: 'Persistent storage' }).first()).toBeVisible();

        await addVolume(page, volumeName, '/app/logs');
        await expect(page.getByRole('status').filter({ hasText: /Volume added successfully/ })).toBeVisible();

        await page.reload();
        await expect(volumeRow(page, `${application.applicationUuid}-${volumeName}`).first()).toBeVisible();

        const stored = await root.get<Storages>(`applications/${application.applicationUuid}/storages`);
        expect(stored.status, JSON.stringify(stored.body)).toBe(200);
        const volume = stored.body.persistent_storages.find((item) => item.name === `${application.applicationUuid}-${volumeName}`);
        expect(volume?.mount_path).toBe('/app/logs');
    });

    await test.step('the maintenance screen turns maintenance mode on', async () => {
        const maintenance = `${applicationPath(applicationPage)}/maintenance`;
        await page.goto(maintenance);
        await expect(page.getByRole('main').getByRole('heading', { name: 'Maintenance mode' })).toBeVisible();

        await enableMaintenance(page);

        await page.reload();
        await expect(page.getByRole('main').getByText('On', { exact: true }).first()).toBeVisible();
    });

    const databaseUuid = await test.step('create a standalone database on the Coolify host', async () => {
        const servers = await root.get<Server[]>('servers');
        expect(servers.status).toBe(200);
        const host = servers.body.find((server) => server.is_coolify_host);
        test.skip(!host, 'the instance has no Coolify host server');

        const created = await root.post<{ uuid: string }>('databases/postgresql', {
            data: {
                project_uuid: project.uuid,
                environment_uuid: environment.uuid,
                server_uuid: host!.uuid,
                name: name('shared-db'),
            },
        });
        expect(created.status, JSON.stringify(created.body)).toBe(201);

        return created.body.uuid;
    });

    try {
        await test.step('the database storage screen adds a volume too', async () => {
            const databasePage = { projectUuid: project.uuid, environmentUuid: environment.uuid, resourceUuid: databaseUuid };
            await page.goto(`${databasePath(databasePage)}/persistent-storage`);
            await expect(page.getByRole('main').getByRole('heading', { name: 'Persistent storage' }).first()).toBeVisible();

            await addVolume(page, volumeName, '/var/lib/example');
            await expect(page.getByRole('status').filter({ hasText: /Volume added successfully/ })).toBeVisible();

            const stored = await root.get<Storages>(`databases/${databaseUuid}/storages`);
            expect(stored.status, JSON.stringify(stored.body)).toBe(200);
            const volume = stored.body.persistent_storages.find((item) => item.name === `${databaseUuid}-${volumeName}`);
            expect(volume?.mount_path).toBe('/var/lib/example');
        });
    } finally {
        await deleteDatabase(root, databaseUuid);
    }
});

async function deleteDatabase(root: ApiClient, uuid: string): Promise<void> {
    const response = await root.delete(`databases/${uuid}`);
    expect([200, 404]).toContain(response.status);
}
