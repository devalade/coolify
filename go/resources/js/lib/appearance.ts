/**
 * The appearance choices of this browser. They live in localStorage under the
 * keys the PHP application uses, so a browser keeps its choice on both stacks.
 */
export type ThemeChoice = 'light' | 'system' | 'dark';
export type UiScale = '80' | '90' | '100';

export const themeChoices: ThemeChoice[] = ['light', 'system', 'dark'];
export const uiScales: UiScale[] = ['80', '90', '100'];

export function storedTheme(): ThemeChoice {
    const stored = window.localStorage.getItem('theme');

    // PHP Coolify defaults to dark when the browser has no stored choice.
    return stored === 'light' || stored === 'system' ? stored : 'dark';
}

export function storedUiScale(): UiScale {
    const stored = window.localStorage.getItem('uiScale');

    return stored === '80' || stored === '90' ? stored : '100';
}

/** Applies the stored choices to the page. Phones always show 100%. */
export function applyAppearance(): void {
    const root = document.documentElement;
    const theme = storedTheme();
    const dark = theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
    root.classList.toggle('dark', dark);
    root.dataset.theme = dark ? 'dark' : 'light';

    const phone = window.matchMedia('(max-width: 639px)').matches;
    root.style.fontSize = phone ? '' : `${storedUiScale()}%`;
}

export function setTheme(theme: ThemeChoice): void {
    window.localStorage.setItem('theme', theme);
    applyAppearance();
}

export function setUiScale(scale: UiScale): void {
    window.localStorage.setItem('uiScale', scale);
    applyAppearance();
}
