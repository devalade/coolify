import { expect, test } from '../fixtures.js';
import {
    continueButton,
    generateKey,
    openOnboarding,
    privateKeyField,
    publicKeyField,
    serverType,
    skipSetup,
} from './pages/onboarding.js';
import { dismissPopups } from './pages/popups.js';

/**
 * The onboarding wizard of task U-02: the welcome page, the platform overview,
 * the server type choice, and the SSH key steps. The wizard stays reachable at
 * /onboarding after the setup is skipped, so these tests do not depend on the
 * instance being fresh.
 */

test.describe.configure({ mode: 'serial' });

test.describe('onboarding', () => {
    test('the welcome page opens the server type step', async ({ page }) => {
        await openOnboarding(page);

        await continueButton(page).click();
        await expect(page.getByRole('heading', { name: 'Choose Server Type' })).toBeVisible();
        await expect(serverType(page, 'This machine')).toBeVisible();
        await expect(serverType(page, 'IP address or domain')).toBeVisible();
    });

    test('the platform overview is reachable from its step', async ({ page }) => {
        await page.goto('/onboarding?step=explanation');
        await expect(page.getByRole('heading', { name: 'Platform Overview' })).toBeVisible();

        await continueButton(page).click();
        await expect(page.getByRole('heading', { name: 'Choose Server Type' })).toBeVisible();
    });

    test('the remote branch generates an SSH key pair', async ({ page }) => {
        await openOnboarding(page);
        await continueButton(page).click();
        await expect(page.getByRole('heading', { name: 'Choose Server Type' })).toBeVisible();

        await serverType(page, 'IP address or domain').click();
        await expect(page.getByRole('heading', { name: 'SSH Authentication' })).toBeVisible();

        await generateKey(page).click();
        await expect(page.getByRole('heading', { name: 'SSH Key Configuration' })).toBeVisible();
        await expect(privateKeyField(page)).toHaveValue(/-----BEGIN OPENSSH PRIVATE KEY-----/);
        await expect(publicKeyField(page)).toHaveValue(/^ssh-ed25519 /);
    });

    test('skip setup opens the dashboard', async ({ page }) => {
        await dismissPopups(page);
        await openOnboarding(page);

        await skipSetup(page).click();

        await expect(page).not.toHaveURL(/\/onboarding/);
        await expect(page.getByRole('main')).toBeVisible();
    });
});
