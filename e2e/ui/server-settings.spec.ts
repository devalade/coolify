import { expect, test } from '../fixtures.js';
import { generatePrivateKey, openNewServer, submitNewServer } from './pages/servers.js';
import { regenerateCaCertificate, section, serverRow, showCertificate } from './pages/server-settings.js';

type PrivateKey = { uuid: string; name: string };

/**
 * The server screens of one server that is not validated: the list shows it, the private key screen adds a key,
 * and the CA certificate screen regenerates the certificate. It runs on PHP and Go without an SSH target.
 */
const serverTest = test.extend<{ removeAfterTest: { server: (uuid: string) => void; keys: (names: string[]) => void } }>({
    removeAfterTest: async ({ api }, use) => {
        const servers: string[] = [];
        const keys: string[] = [];
        await use({ server: (uuid) => servers.push(uuid), keys: (names) => keys.push(...names) });

        const root = await api.root();
        for (const uuid of servers) {
            expect([200, 404]).toContain((await root.delete(`servers/${uuid}`)).status);
        }
        const all = (await root.get<PrivateKey[]>('security/keys')).body;
        for (const key of all.filter((candidate) => keys.includes(candidate.name))) {
            expect((await root.delete(`security/keys/${key.uuid}`)).status).toBe(200);
        }
    },
});

serverTest('a server is listed and its private key and CA certificate screens work', async ({ page, name, removeAfterTest }) => {
    serverTest.setTimeout(3 * 60_000);
    const serverName = name('settings');

    await serverTest.step('create a server with a generated key', async () => {
        await openNewServer(page);
        const keyName = await generatePrivateKey(page);
        removeAfterTest.keys([keyName]);

        const uuid = await submitNewServer(page, { name: serverName, host: `${name('host')}.invalid` });
        removeAfterTest.server(uuid);
        await expect(page.getByRole('main').getByText(serverName, { exact: true }).first()).toBeVisible();

        await serverTest.step('the list shows the server with its validation status', async () => {
            await page.goto('/servers');
            await expect(page.getByRole('heading', { name: 'Servers', level: 1 })).toBeVisible();
            await expect(page.getByRole('main').getByRole('link', { name: 'New server' })).toBeVisible();
            await expect(serverRow(page, serverName)).toContainText('Validation required');
            await serverRow(page, serverName).click();
            await expect(page).toHaveURL(new RegExp(`/server/${uuid}$`));
        });

        await serverTest.step('the private key screen shows the key of the server', async () => {
            await page.goto(`/server/${uuid}/private-key`);
            await expect(section(page, 'Private key')).toBeVisible();
            await expect(page.getByRole('main').getByText(keyName, { exact: true })).toBeVisible();
            await expect(page.getByRole('main').getByText('Active', { exact: true })).toBeVisible();
            await expect(page.getByRole('button', { name: 'Add', exact: true })).toBeVisible();
            await expect(page.getByRole('button', { name: 'Check connection', exact: true })).toBeVisible();
        });

        await serverTest.step('the CA certificate screen regenerates the certificate', async () => {
            await page.goto(`/server/${uuid}/ca-certificate`);
            await expect(section(page, 'CA certificate')).toBeVisible();
            await expect(page.getByText('Certificate hidden', { exact: true })).toBeVisible();

            await regenerateCaCertificate(page);
            const editor = await showCertificate(page);
            await expect(editor).toHaveValue(/BEGIN CERTIFICATE/);
        });
    });
});
