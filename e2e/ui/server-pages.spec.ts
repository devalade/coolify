import { expect, test } from '../fixtures.js';
import { generatePrivateKey, openNewServer, submitNewServer } from './pages/servers.js';

type PrivateKey = { uuid: string; name: string };

/**
 * The server pages of task U-15b open on a server and show their heading, and the old security links still reach the
 * section that replaced them. It runs on PHP and Go without an SSH target: the server is not validated, so no page
 * calls the host.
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

serverTest('a server shows its resources, log drains, metrics, runner, transfer, and tunnel pages', async ({
    page,
    name,
    removeAfterTest,
}) => {
    serverTest.setTimeout(3 * 60_000);
    const serverName = name('pages');

    await serverTest.step('create a server with a generated key', async () => {
        await openNewServer(page);
        const keyName = await generatePrivateKey(page);
        removeAfterTest.keys([keyName]);

        const uuid = await submitNewServer(page, { name: serverName, host: `${name('host')}.invalid` });
        removeAfterTest.server(uuid);
        await expect(page.getByRole('main').getByText(serverName, { exact: true }).first()).toBeVisible();

        for (const [path, heading] of [
            ['resources', /^Resources$/],
            ['log-drains', /^Log drains$/],
            ['metrics', /^Metrics$/],
            ['github-runners', /GitHub Actions runners|No organization GitHub App/],
            ['transfer', /^Transfer server$/],
            ['cloudflare-tunnel', /^Cloudflare Tunnel$/],
        ] as const) {
            await serverTest.step(`the ${path} page opens`, async () => {
                await page.goto(`/server/${uuid}/${path}`);
                await expect(page.getByRole('main')).toContainText(heading);
            });
        }
    });

    await serverTest.step('the old security links reach the security page', async () => {
        const uuid = new URL(page.url()).pathname.split('/')[2];
        for (const [page_, section] of [
            ['terminal-access', '#server-terminal-access-section'],
            ['host-key', '#server-host-key-section'],
        ] as const) {
            await page.goto(`/server/${uuid}/security/${page_}`);
            await expect(page).toHaveURL(new RegExp(`/server/${uuid}/security${section}$`));
        }
        await page.goto(`/server/${uuid}/security/image-scanning`);
        await expect(page).toHaveURL(new RegExp(`/server/${uuid}/security/vulnerabilities$`));
    });
});
