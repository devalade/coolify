import { expect, test, type ApiClient } from '../fixtures.js';
import {
    databaseErrorText,
    databaseField,
    databaseSavedToast,
    databaseSettingsNav,
    databaseSettingsNavItem,
    openDatabaseSettings,
    saveDatabaseChanges,
    type DatabaseLocation,
} from './pages/databases.js';

type Environment = { uuid: string; name: string };
type Server = { uuid: string; name: string; is_coolify_host: boolean };
type Project = { uuid: string; name: string };

/**
 * The project that holds the databases of this spec. It stays between runs, and every run deletes its own
 * databases, because a project that holds a resource cannot be deleted through the API.
 */
const PROJECT_NAME = 'u06-database-checks';

/** Deletes the databases that a test created. */
const databaseTest = test.extend<{ removeAfterTest: { database: (uuid: string) => void } }>({
    removeAfterTest: async ({ api }, use) => {
        const databases: string[] = [];
        await use({ database: (uuid) => databases.push(uuid) });

        const root = await api.root();
        for (const uuid of databases) {
            expect([200, 404]).toContain((await root.delete(`databases/${uuid}`)).status);
        }
    },
});

/** Creates a database of the engine on the Coolify host, through the API that both stacks serve. */
async function createDatabase(
    root: ApiClient,
    engine: 'postgresql' | 'mysql',
    name: string,
    location: Omit<DatabaseLocation, 'databaseUuid'>,
): Promise<string> {
    const servers = await root.get<Server[]>('servers');
    expect(servers.status).toBe(200);
    const host = servers.body.find((server) => server.is_coolify_host);
    databaseTest.skip(!host, 'the instance has no Coolify host server');

    const created = await root.post<{ uuid: string }>(`databases/${engine}`, {
        data: {
            project_uuid: location.projectUuid,
            environment_uuid: location.environmentUuid,
            server_uuid: host!.uuid,
            name,
        },
    });
    expect(created.status, JSON.stringify(created.body)).toBe(201);

    return created.body.uuid;
}

async function productionEnvironment(root: ApiClient, projectUuid: string): Promise<Environment> {
    const environments = await root.get<Environment[]>(`projects/${projectUuid}/environments`);
    expect(environments.status).toBe(200);
    const production = environments.body.find((environment) => environment.name === 'production') ?? environments.body[0];
    expect(production).toBeTruthy();

    return production;
}

/** Finds or creates the project of the spec. */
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

/** The project, its production environment, and a database of the engine. */
async function databaseFixture(
    root: ApiClient,
    name: (label: string) => string,
    removeAfterTest: { database: (uuid: string) => void },
    engine: 'postgresql' | 'mysql',
    label: string,
): Promise<{ databaseUuid: string; databaseName: string; location: DatabaseLocation }> {
    const project = await sharedProject(root);
    const environment = await productionEnvironment(root, project.uuid);
    const databaseName = name(label);
    const location = { projectUuid: project.uuid, environmentUuid: environment.uuid };
    const databaseUuid = await createDatabase(root, engine, databaseName, location);
    removeAfterTest.database(databaseUuid);

    return { databaseUuid, databaseName, location: { ...location, databaseUuid } };
}

databaseTest.describe('database settings', () => {
    databaseTest('the PostgreSQL settings page saves the general and credential values, which stay after a reload', async ({ page, api, name, removeAfterTest }) => {
        const root = await api.root();
        const fixture = await databaseFixture(root, name, removeAfterTest, 'postgresql', 'pg-settings');
        const renamed = name('pg-settings-renamed');

        await databaseTest.step('the page shows the general screen with its active entry', async () => {
            await openDatabaseSettings(page, fixture.location);
            await expect(databaseField(page, 'Name')).toHaveValue(fixture.databaseName);
            await expect(databaseSettingsNav(page)).toBeVisible();
            await expect(databaseSettingsNavItem(page)).toBeVisible();
            await expect(databaseField(page, 'Image')).toHaveValue(/postgres/);
        });

        await databaseTest.step('the PostgreSQL fields are on the page', async () => {
            for (const label of ['Name', 'Description', 'Username', 'Password', 'Initial database', 'Initial database arguments', 'Host authentication method', 'Public port', 'Proxy timeout', 'Port mappings', 'Custom Docker options', 'Custom PostgreSQL configuration']) {
                await expect(databaseField(page, label), label).toBeVisible();
            }
            await expect(databaseField(page, 'Root password')).toHaveCount(0);
        });

        await databaseTest.step('edit the values and save', async () => {
            await databaseField(page, 'Name').fill(renamed);
            await databaseField(page, 'Description').fill('Managed in the UI');
            await databaseField(page, 'Username').fill('appuser');
            await databaseField(page, 'Initial database').fill('appdb');
            await databaseField(page, 'Port mappings').fill('3001:5432');
            await databaseField(page, 'Public port').fill('25432');
            await databaseField(page, 'Custom Docker options').fill('--cap-add SYS_ADMIN');
            await databaseField(page, 'Custom PostgreSQL configuration').fill('max_connections = 200');
            await saveDatabaseChanges(page);
            await expect(databaseSavedToast(page)).toBeVisible();
        });

        await databaseTest.step('the saved values stay after a reload', async () => {
            await page.reload();
            await expect(databaseField(page, 'Name')).toHaveValue(renamed);
            await expect(databaseField(page, 'Description')).toHaveValue('Managed in the UI');
            await expect(databaseField(page, 'Username')).toHaveValue('appuser');
            await expect(databaseField(page, 'Initial database')).toHaveValue('appdb');
            await expect(databaseField(page, 'Port mappings')).toHaveValue('3001:5432');
            await expect(databaseField(page, 'Public port')).toHaveValue('25432');
            await expect(databaseField(page, 'Custom Docker options')).toHaveValue('--cap-add SYS_ADMIN');
            await expect(databaseField(page, 'Custom PostgreSQL configuration')).toHaveValue('max_connections = 200');
        });
    });

    databaseTest('the MySQL settings page shows and saves the MySQL fields, not the PostgreSQL ones', async ({ page, api, name, removeAfterTest }) => {
        const root = await api.root();
        const fixture = await databaseFixture(root, name, removeAfterTest, 'mysql', 'mysql-settings');

        await openDatabaseSettings(page, fixture.location);

        for (const label of ['Image', 'Root password', 'Normal user', 'Normal user password', 'Custom MySQL configuration']) {
            await expect(databaseField(page, label), label).toBeVisible();
        }
        await expect(databaseField(page, 'Initial database arguments')).toHaveCount(0);

        await databaseField(page, 'Normal user').fill('appuser');
        await databaseField(page, 'Custom MySQL configuration').fill('max_connections = 200');
        await saveDatabaseChanges(page);
        await expect(databaseSavedToast(page)).toBeVisible();

        await page.reload();
        await expect(databaseField(page, 'Normal user')).toHaveValue('appuser');
        await expect(databaseField(page, 'Custom MySQL configuration')).toHaveValue('max_connections = 200');
    });

    databaseTest('a database without a name does not save, and the page says why', async ({ page, api, name, removeAfterTest }) => {
        const root = await api.root();
        const fixture = await databaseFixture(root, name, removeAfterTest, 'postgresql', 'pg-invalid');

        await openDatabaseSettings(page, fixture.location);
        await databaseField(page, 'Name').fill('');
        await saveDatabaseChanges(page);

        await expect(databaseErrorText(page)).toBeVisible();

        await page.reload();
        await expect(databaseField(page, 'Name')).toHaveValue(fixture.databaseName);
    });
});
