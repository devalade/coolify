import { Form } from '@inertiajs/react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface ConfirmPasswordProps {
    status?: string | null;
    error?: string | null;
}

export default function ConfirmPassword({ status, error }: ConfirmPasswordProps) {
    return (
        <AuthShell
            title="Coolify"
            description="Confirm your password to continue to this secure area."
            status={status}
            error={error}
        >
            <p className="text-muted-foreground text-sm">
                This is a secure area. Please confirm your password before continuing.
            </p>
            <Form action="/user/confirm-password" method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password">Password</Label>
                            <Input
                                id="password"
                                name="password"
                                type="password"
                                autoComplete="current-password"
                                autoFocus
                                required
                            />
                        </div>
                        <Button type="submit" className="w-full" disabled={processing}>
                            Confirm password
                        </Button>
                    </>
                )}
            </Form>
        </AuthShell>
    );
}
