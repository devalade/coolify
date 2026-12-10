import { Check } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import ProfileTabs from '@/components/profile/ProfileTabs';
import { sectionClass } from '@/components/profile/types';
import { setTheme, setUiScale, storedTheme, storedUiScale, type ThemeChoice, type UiScale } from '@/lib/appearance';
import { cn } from '@/lib/utils';

interface Props {
    shell: Shell;
}

const themes: { value: ThemeChoice; label: string; description: string; preview: string }[] = [
    { value: 'light', label: 'Light', description: 'Bright surfaces and dark text.', preview: 'bg-white' },
    {
        value: 'system',
        label: 'System',
        description: 'Follow your operating system.',
        preview: 'bg-gradient-to-r from-white via-neutral-400 to-[#050505]',
    },
    { value: 'dark', label: 'Dark', description: 'Dark surfaces and soft contrast.', preview: 'bg-[#181818]' },
];

const scales: { value: UiScale; label: string; description: string; size: string }[] = [
    { value: '80', label: '80%', description: 'Show more content on the screen.', size: 'text-base' },
    { value: '90', label: '90%', description: 'Smaller text and controls.', size: 'text-lg' },
    { value: '100', label: '100%', description: 'The default size.', size: 'text-xl' },
];

function Choice({
    selected,
    label,
    description,
    onSelect,
    children,
}: {
    selected: boolean;
    label: string;
    description: string;
    onSelect: () => void;
    children: React.ReactNode;
}) {
    return (
        <button
            type="button"
            aria-pressed={selected}
            onClick={onSelect}
            className={cn(
                'bg-background overflow-hidden rounded-[10px] border text-left transition-[border-color,box-shadow] hover:shadow-sm',
                selected ? 'border-primary ring-primary/25 ring-2' : 'hover:border-foreground/20',
            )}
        >
            <div className="flex h-20 items-center justify-center border-b">{children}</div>
            <div className="p-3">
                <div className="flex items-center justify-between gap-2">
                    <span className="text-[13px] font-semibold">{label}</span>
                    {selected ? <Check aria-hidden="true" className="text-primary size-4" /> : null}
                </div>
                <p className="text-muted-foreground mt-1 text-[11px] leading-5">{description}</p>
            </div>
        </button>
    );
}

/** The appearance of this browser: color theme and UI scale. */
export default function Appearance({ shell }: Props) {
    const [theme, setThemeState] = useState<ThemeChoice>(() => storedTheme());
    const [scale, setScaleState] = useState<UiScale>(() => storedUiScale());

    return (
        <AppShell shell={shell} title="Appearance">
            <div className="flex flex-col gap-5">
                <ProfileTabs active="appearance" />

                <section className={sectionClass}>
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Color theme</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Choose the color scheme used in this browser.
                        </p>
                    </header>
                    <div className="grid gap-3 p-4 sm:grid-cols-3">
                        {themes.map((option) => (
                            <Choice
                                key={option.value}
                                selected={theme === option.value}
                                label={option.label}
                                description={option.description}
                                onSelect={() => {
                                    setTheme(option.value);
                                    setThemeState(option.value);
                                }}
                            >
                                <div className={cn('flex size-full items-center justify-center', option.preview)}>
                                    <div className="h-8 w-20 rounded-md border border-black/10 bg-neutral-100/80 shadow-sm" />
                                </div>
                            </Choice>
                        ))}
                    </div>
                </section>

                <section className={sectionClass}>
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">UI scale</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Choose the size of text and controls. Phones always use 100%.
                        </p>
                    </header>
                    <div className="grid gap-3 p-4 sm:grid-cols-3">
                        {scales.map((option) => (
                            <Choice
                                key={option.value}
                                selected={scale === option.value}
                                label={option.label}
                                description={option.description}
                                onSelect={() => {
                                    setUiScale(option.value);
                                    setScaleState(option.value);
                                }}
                            >
                                <span className={cn('font-semibold', option.size)}>Aa</span>
                            </Choice>
                        ))}
                    </div>
                </section>
            </div>
        </AppShell>
    );
}
