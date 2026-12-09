import { Form, Link } from '@inertiajs/react';

import { Button, buttonVariants } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface OauthProvider {
    provider: string;
    label: string;
}

interface LoginProps {
    status?: string | null;
    error?: string | null;
    registrationEnabled: boolean;
    canResetPassword: boolean;
    oauthProviders: OauthProvider[];
}

export default function Login({ status, error, registrationEnabled, canResetPassword, oauthProviders }: LoginProps) {
    return (
        <AuthShell
            title="Coolify"
            description="Sign in to manage your applications and infrastructure."
            status={status}
            error={error}
            footer={
                registrationEnabled ? (
                    <>
                        New to Coolify?{' '}
                        <Link href="/register" className="text-primary underline underline-offset-4">
                            Register now
                        </Link>
                    </>
                ) : (
                    'Registration is disabled.'
                )
            }
        >
            <Form action="/login" method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="email">Email</Label>
                            <Input id="email" name="email" type="email" autoComplete="email" autoFocus required />
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password">Password</Label>
                            <Input
                                id="password"
                                name="password"
                                type="password"
                                autoComplete="current-password"
                                required
                            />
                        </div>
                        {canResetPassword ? (
                            <div className="flex justify-end">
                                <Link
                                    href="/forgot-password"
                                    className="text-primary text-sm underline underline-offset-4"
                                >
                                    Forgot your password?
                                </Link>
                            </div>
                        ) : null}
                        <Button type="submit" className="w-full" disabled={processing}>
                            Login
                        </Button>
                    </>
                )}
            </Form>
            {oauthProviders.length > 0 ? (
                <div className="flex flex-col gap-2">
                    <p className="text-muted-foreground text-center text-xs">Or continue with</p>
                    {oauthProviders.map((provider) => (
                        <a
                            key={provider.provider}
                            href={`/auth/${provider.provider}/redirect`}
                            className={buttonVariants({ variant: 'outline' })}
                        >
                            {provider.label}
                        </a>
                    ))}
                </div>
            ) : null}
        </AuthShell>
    );
}
