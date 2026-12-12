import { expect, test } from '../fixtures.js';
import { sshTarget } from '../lib/env.js';
import { addPrivateKey, generatePrivateKey, openNewServer, submitNewServer, validateServer, revalidateButton } from './pages/servers.js';
import { serverSection, serverSidebarLink } from './pages/server-proxy.js';

type PrivateKey = { uuid: string; name: string };

const target = sshTarget();
const NEEDS_TARGET = 'needs an SSH target: set SSH_TARGET_HOST and SSH_TARGET_KEY_FILE (e2e/ssh-target.sh)';

/**
 * The proxy, Sentinel and analytics screens of a server. The first journey needs no SSH target: a server that is not
 * validated shows the empty state of each screen. The second one validates a server, then reads the generated proxy
 * configuration, adds a dynamic configuration, and opens the certificate, log, Sentinel and analytics screens.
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

serverTest('the proxy, Sentinel and analytics screens ask for server validation first', async ({ page, name, removeAfterTest }) => {
    serverTest.setTimeout(3 * 60_000);
    const serverName = name('u14-settings');

    await serverTest.step('create a server that is not validated', async () => {
        await openNewServer(page);
        removeAfterTest.keys([await generatePrivateKey(page)]);
        const uuid = await submitNewServer(page, { name: serverName, host: `${name('host')}.invalid` });
        removeAfterTest.server(uuid);

        await page.goto(`/server/${uuid}/proxy`);
        await expect(page.getByText('Server validation required', { exact: true }).first()).toBeVisible();

        await page.goto(`/server/${uuid}/sentinel`);
        await expect(page.getByText('Server validation required', { exact: true }).first()).toBeVisible();

        await page.goto(`/server/${uuid}/analytics`);
        await expect(serverSection(page, 'Traffic analytics')).toBeVisible();
        await expect(page.getByText('Traffic analytics is disabled', { exact: true })).toBeVisible();
    });
});

serverTest('proxy, Sentinel and analytics screens work on a validated server', async ({ page, name, removeAfterTest }) => {
    serverTest.skip(!target, NEEDS_TARGET);
    serverTest.setTimeout(20 * 60_000);
    const serverName = name('u14-server');

    // The SSH target only accepts its own key, so the journey adds that key instead of generating one.
    const keyName = name('u14-key');
    await openNewServer(page);
    removeAfterTest.keys([keyName]);
    await expect(await addPrivateKey(page, keyName, target!.privateKey)).toBeHidden();
    const uuid = await submitNewServer(page, { name: serverName, host: target!.host, port: target!.port, user: target!.user });
    removeAfterTest.server(uuid);

    await serverTest.step('validate the server', async () => {
        const dialog = await validateServer(page);
        for (const step of [
            'Server is reachable',
            'Supported OS type',
            'Prerequisites are installed',
            'Docker is installed',
            'Docker Compose is installed',
            'Minimum Docker version',
        ]) {
            await expect(dialog.getByText(step, { exact: false }).first(), step).toBeVisible({ timeout: 8 * 60_000 });
        }
        await dialog
            .getByRole('button', { name: /Close/i })
            .first()
            .click();
        await expect(revalidateButton(page)).toBeVisible({ timeout: 60_000 });
    });

    await serverTest.step('the proxy configuration page shows the generated Traefik configuration', async () => {
        await page.goto(`/server/${uuid}/proxy`);
        await expect(serverSection(page, 'Proxy configuration')).toBeVisible();
        await expect(serverSection(page, 'Routing behavior')).toBeVisible();
        await expect(serverSection(page, 'Traefik configuration')).toBeVisible();
        await expect(page.getByLabel(/Configuration file/)).toHaveValue(/coolify-proxy/, { timeout: 60_000 });
        await expect(serverSidebarLink(page, 'Proxy')).toBeVisible();
    });

    await serverTest.step('the dynamic configuration and log screens open', async () => {
        await page.goto(`/server/${uuid}/proxy/dynamic`);
        await expect(serverSection(page, 'Dynamic configurations')).toBeVisible();

        await page.goto(`/server/${uuid}/proxy/certificates`);
        await expect(serverSection(page, 'TLS certificates')).toBeVisible();

        await page.goto(`/server/${uuid}/proxy/logs`);
        await expect(serverSection(page, 'Proxy logs')).toBeVisible();

        await page.goto(`/server/${uuid}/sentinel`);
        await expect(serverSection(page, 'Sentinel')).toBeVisible();
        await expect(serverSection(page, 'Connection')).toBeVisible();

        await page.goto(`/server/${uuid}/sentinel/logs`);
        await expect(serverSection(page, 'Sentinel logs')).toBeVisible();

        await page.goto(`/server/${uuid}/analytics`);
        await expect(serverSection(page, 'Traffic analytics')).toBeVisible();
        await expect(page.getByText('Traffic analytics is disabled', { exact: true })).toBeVisible();
    });
});
