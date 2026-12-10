import { expect, type Locator, type Page } from '@playwright/test';

/** A settings section of a server page, such as "Proxy configuration". */
export const serverSection = (page: Page, title: string): Locator =>
    page.getByRole('main').getByText(title, { exact: true }).first();

/** The link of the server settings sidebar, on PHP and on Go. */
export const serverSidebarLink = (page: Page, name: string): Locator =>
    page
        .getByRole('navigation')
        .getByRole('link', { name, exact: true })
        .first();
