import { expect, type Page } from '@playwright/test';

/** The onboarding wizard of App\Livewire\Boarding\Index, at /onboarding. */
export async function openOnboarding(page: Page): Promise<void> {
    await page.goto('/onboarding');
    await expect(page.getByRole('heading', { name: 'Welcome to Coolify', level: 1 })).toBeVisible();
}

/** The Continue button of the welcome and overview steps. */
export const continueButton = (page: Page) => page.getByRole('button', { name: 'Continue', exact: true });

/** A server type card of the Choose Server Type step. Its accessible name holds the description too. */
export const serverType = (page: Page, name: 'This machine' | 'IP address or domain') =>
    page.getByRole('button', { name });

/** The Generate new key card of the SSH Authentication step. */
export const generateKey = (page: Page) => page.getByRole('button', { name: 'Generate new key' });

/** The footer button that turns the wizard off. */
export const skipSetup = (page: Page) => page.getByRole('button', { name: 'Skip setup', exact: true });

/** The generated private key of the SSH Key Configuration step. */
export const privateKeyField = (page: Page) => page.getByLabel('Private Key');

/** The generated public key of the SSH Key Configuration step. */
export const publicKeyField = (page: Page) => page.getByLabel('Public Key');
