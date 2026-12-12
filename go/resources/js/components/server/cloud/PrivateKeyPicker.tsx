import { router } from '@inertiajs/react';
import { ChevronDown, Plus } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { AddPrivateKeyDialog } from '@/components/server/AddPrivateKeyDialog';
import type { PrivateKeyOption } from '@/components/server/types';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

interface PrivateKeyPickerProps {
    privateKeys: PrivateKeyOption[];
    value: number | null;
    onChange: (id: number) => void;
    canCreateKey: boolean;
    error?: string;
    /** Props to reload after a key is generated; the form keeps its other state. */
    reloadOnly?: string[];
}

const triggerClass =
    'border-input bg-transparent flex h-9 w-full items-center justify-between gap-2 rounded-md border px-3 text-left text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

const menuItemClass = 'hover:bg-accent flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-[13px]';

/** The private key choice of the server forms, with the "New key" menu. */
export function PrivateKeyPicker({
    privateKeys,
    value,
    onChange,
    canCreateKey,
    error,
    reloadOnly,
}: PrivateKeyPickerProps) {
    const [listOpen, setListOpen] = useState(false);
    const [menuOpen, setMenuOpen] = useState(false);
    const [manualOpen, setManualOpen] = useState(false);
    const menuRef = useRef<HTMLDivElement>(null);
    const listRef = useRef<HTMLDivElement>(null);

    useEffect(() => {
        const onPointerDown = (event: MouseEvent) => {
            if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
                setMenuOpen(false);
            }
            if (listRef.current && !listRef.current.contains(event.target as Node)) {
                setListOpen(false);
            }
        };
        window.addEventListener('mousedown', onPointerDown);

        return () => window.removeEventListener('mousedown', onPointerDown);
    }, []);

    const current = privateKeys.find((key) => key.id === value);

    const generate = (kind: 'ed25519' | 'rsa') => {
        setMenuOpen(false);
        router.post('/servers/keys/generate', { type: kind }, { preserveScroll: true, only: reloadOnly });
    };

    return (
        <>
            <div className="flex items-end gap-3">
                <div ref={listRef} className="relative min-w-0 flex-1">
                    <p className="mb-1.5 text-[12px] font-medium">Private key</p>
                    <button
                        type="button"
                        aria-label="Private key"
                        aria-expanded={listOpen}
                        onClick={() => {
                            setMenuOpen(false);
                            setListOpen((open) => !open);
                        }}
                        className={triggerClass}
                    >
                        <span className="truncate">{current ? current.name : 'Select a private key'}</span>
                        <ChevronDown aria-hidden="true" className="size-3.5 opacity-55" />
                    </button>
                    {listOpen ? (
                        <div
                            role="listbox"
                            aria-label="Private keys"
                            className="bg-popover text-popover-foreground absolute z-50 mt-1 max-h-64 w-full overflow-y-auto rounded-lg border p-1 shadow-md"
                        >
                            {privateKeys.length === 0 ? (
                                <p className="text-muted-foreground px-2 py-1.5 text-[12px]">No private keys yet.</p>
                            ) : null}
                            {privateKeys.map((key) => (
                                <button
                                    key={key.id}
                                    type="button"
                                    role="option"
                                    aria-selected={key.id === value}
                                    onClick={() => {
                                        onChange(key.id);
                                        setListOpen(false);
                                    }}
                                    className={cn(
                                        'hover:bg-accent flex w-full items-center rounded-md px-2 py-1.5 text-left text-[13px]',
                                        key.id === value && 'bg-accent font-medium',
                                    )}
                                >
                                    <span className="truncate">{key.name}</span>
                                </button>
                            ))}
                        </div>
                    ) : null}
                    {error ? <p className="text-destructive mt-1 text-xs">{error}</p> : null}
                </div>

                {canCreateKey ? (
                    <div ref={menuRef} className="relative shrink-0">
                        <Button
                            type="button"
                            onClick={() => {
                                setListOpen(false);
                                setMenuOpen((open) => !open);
                            }}
                            aria-haspopup="menu"
                            aria-expanded={menuOpen}
                        >
                            <Plus aria-hidden="true" className="size-3.5" />
                            New key
                            <ChevronDown aria-hidden="true" className="size-3 opacity-55" />
                        </Button>
                        {menuOpen ? (
                            <div
                                role="menu"
                                className="bg-popover text-popover-foreground absolute right-0 z-50 mt-1 w-52 rounded-lg border p-1 shadow-md"
                            >
                                <button
                                    type="button"
                                    role="menuitem"
                                    className={menuItemClass}
                                    onClick={() => generate('ed25519')}
                                >
                                    Generate ED25519
                                </button>
                                <button
                                    type="button"
                                    role="menuitem"
                                    className={menuItemClass}
                                    onClick={() => generate('rsa')}
                                >
                                    Generate RSA
                                </button>
                                <button
                                    type="button"
                                    role="menuitem"
                                    className={menuItemClass}
                                    onClick={() => {
                                        setMenuOpen(false);
                                        setManualOpen(true);
                                    }}
                                >
                                    Add manually
                                </button>
                            </div>
                        ) : null}
                    </div>
                ) : null}
            </div>
            <AddPrivateKeyDialog open={manualOpen} onOpenChange={setManualOpen} />
        </>
    );
}
