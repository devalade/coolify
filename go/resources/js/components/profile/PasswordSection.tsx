import { Link, useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import { sectionClass } from './types';

/** The password card. The form posts to the Fortify route PUT /user/password. */
export default function PasswordSection() {
    const form = useForm({ current_password: '', password: '', password_confirmation: '' });

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.put('/user/password', {
            errorBag: 'updatePassword',
            preserveScroll: true,
            onSuccess: () => form.reset(),
        });
    };

    const field = (name: 'current_password' | 'password' | 'password_confirmation', label: string, wide?: boolean) => (
        <div className={wide ? 'grid gap-1.5 sm:col-span-2' : 'grid gap-1.5'}>
            <Label htmlFor={`u19-${name}`}>{label}</Label>
            <Input
                id={`u19-${name}`}
                type="password"
                autoComplete={name === 'current_password' ? 'current-password' : 'new-password'}
                value={form.data[name]}
                onChange={(event) => form.setData(name, event.target.value)}
            />
            {form.errors[name] ? <p className="text-destructive-foreground text-[11px]">{form.errors[name]}</p> : null}
        </div>
    );

    return (
        <form onSubmit={submit} className={sectionClass}>
            <header className="flex items-start justify-between gap-3 border-b px-4 py-3">
                <div>
                    <h2 className="text-[13px] font-semibold">Password</h2>
                    <p className="text-muted-foreground max-w-2xl text-[11px]">
                        Changing your password signs out every active session. Your API tokens keep working, so check
                        them on the{' '}
                        <Link className="underline" href="/security/api-tokens">
                            API tokens
                        </Link>{' '}
                        page and revoke the ones that you do not know.
                    </p>
                </div>
                <Button type="submit" size="sm" disabled={form.processing || form.data.password === ''}>
                    Change password
                </Button>
            </header>
            <div className="grid gap-4 p-4 sm:grid-cols-2">
                {field('current_password', 'Current password', true)}
                {field('password', 'New password')}
                {field('password_confirmation', 'Confirm new password')}
            </div>
        </form>
    );
}
