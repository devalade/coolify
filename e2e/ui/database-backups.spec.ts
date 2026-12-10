import { expect, test, type ApiClient } from '../fixtures.js';
import {
    backupAddButton,
    backupField,
    backupRow,
    backupSavedToast,
    backupScheduleModal,
    openDatabaseBackups,
    saveBackup,
    type DatabaseLocation,
} from './pages/database-backups.js';

type Environment = { uuid: string; name: string };
type Server = { uuid: string; name: string; is_coolify_host: boolean };
type Project = { uuid: string; name: string };

const PROJECT_NAME = 'u07-database-backups';

const backupTest = test.extend<{ removeAfterTest: { database: (uuid: string) => void } }>({
    removeAfterTest: async ({ api }, use) => {
        const databases: string[] = [];
        await use({ database: (uuid) => databases.push(uuid) });

        const root = await api.root();
        for (const uuid of databases) {
            expect([200, 404]).toContain((await root.delete(`databases/${uuid}`)).status);
        }
    },
});

async function productionEnvironment(root: ApiClient, projectUuid: string): Promise<Environment> {
    const environments = await root.get<Environment[]>(`projects/${projectUuid}/environments`);
    expect(environments.status).toBe(200);
    const production = environments.body.find((environment) => environment.name === 'production') ?? environments.body[0];
    expect(production).toBeTruthy();

    return production;
}

async function sharedProject(root: ApiClient): Promise<Project> {
    const projects = await root.get<Project[]>('projects');
    expect(projects.status).toBe(200);
    const existing = projects.body.find((project) => project.name === PROJECT_NAME);
    if (existing) {
        return existing;
    }
    const created = await root.post<{ uuid: string }>('projects', { data: { name: PROJECT_NAME } });
    expect(created.status, JSON.stringify(created.body)).toBe(201);

    return { uuid: created.body.uuid, name: PROJECT_NAME };
}

async function databaseFixture(
    root: ApiClient,
    name: (label: string) => string,
    removeAfterTest: { database: (uuid: string) => void },
): Promise<{ databaseName: string; location: DatabaseLocation }> {
    const servers = await root.get<Server[]>('servers');
    expect(servers.status).toBe(200);
    const host = servers.body.find((server) => server.is_coolify_host);
    backupTest.skip(!host, 'the instance has no Coolify host server');

    const project = await sharedProject(root);
    const environment = await productionEnvironment(root, project.uuid);
    const databaseName = name('backups');
    const created = await root.post<{ uuid: string }>('databases/postgresql', {
        data: {
            project_uuid: project.uuid,
            environment_uuid: environment.uuid,
            server_uuid: host!.uuid,
            name: databaseName,
        },
    });
    expect(created.status, JSON.stringify(created.body)).toBe(201);
    removeAfterTest.database(created.body.uuid);

    return {
        databaseName,
        location: { projectUuid: project.uuid, environmentUuid: environment.uuid, databaseUuid: created.body.uuid },
    };
}

backupTest.describe('database backups', () => {
    backupTest('a schedule is created and its frequency is saved', async ({ page, api, name, removeAfterTest }) => {
        const root = await api.root();
        const fixture = await databaseFixture(root, name, removeAfterTest);

        await backupTest.step('the backups page shows its summary', async () => {
            await openDatabaseBackups(page, fixture.location);
            await expect(page.getByRole('heading', { name: 'Database backups' })).toBeVisible();
            await expect(page.getByText('Schedules', { exact: true }).first()).toBeVisible();
        });

        await backupTest.step('create a daily schedule', async () => {
            await backupAddButton(page).click();
            await backupField(page, 'Frequency').fill('daily');
            await page.getByRole('button', { name: 'Add schedule', exact: true }).click();
            await expect(page).toHaveURL(/schedule=/);
            await expect(backupScheduleModal(page)).toBeVisible();
            await expect(backupRow(page, 'daily')).toBeVisible();
        });

        await backupTest.step('change the schedule and save', async () => {
            await backupField(page, 'Frequency').fill('hourly');
            await saveBackup(page);
            await expect(backupSavedToast(page)).toBeVisible();
            await expect(backupRow(page, 'hourly')).toBeVisible();
        });

        await backupTest.step('the saved frequency stays after a reload', async () => {
            await page.reload();
            await expect(backupField(page, 'Frequency')).toHaveValue('hourly');
        });
    });
});
