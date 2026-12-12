import { Form, Link, router } from '@inertiajs/react';
import {
    ArrowRight,
    CheckCircle2,
    Cloud,
    Globe,
    KeyRound,
    Layers,
    MessageSquare,
    Plus,
    RotateCcw,
    Server as ServerIcon,
    Settings,
} from 'lucide-react';
import { useEffect, useState, type ComponentProps, type ReactNode } from 'react';

import { HelpDialog } from '@/components/app-shell/HelpDialog';
import { ProviderIcon } from '@/components/server/cloud/ProviderIcon';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Toaster } from '@/components/ui/sonner';
import { ActivityMonitor } from '@/components/u01/ActivityMonitor';
import { cn } from '@/lib/utils';

interface Option {
    id: number;
    name: string;
}

interface CreatedServer {
    id: number;
    name: string;
    ip: string;
    port: number;
    user: string;
    publicKey: string;
}

interface RemoteServer {
    name: string;
    description: string;
    host: string;
    port: number;
    user: string;
    isCloudflareTunnel: boolean;
}

interface Validation {
    activityId: number | null;
    status: 'idle' | 'running' | 'finished' | 'failed';
    message: string;
}

interface CloudProvider {
    type: string;
    label: string;
    description: string;
    href: string;
}

interface OnboardingProps {
    step: string;
    minDockerVersion: string;
    serverType: string;
    privateKeys: Option[];
    privateKeyType: string;
    selectedPrivateKey: number;
    privateKey: string;
    publicKey: string;
    privateKeyName: string;
    privateKeyDescription: string;
    createdPrivateKey: Option | null;
    createdServer: CreatedServer | null;
    remoteServer: RemoteServer;
    projects: Option[];
    selectedProject: number;
    createdProject: Option | null;
    serverReachable: boolean;
    validation: Validation;
    cloudProviders: CloudProvider[];
}

const STEPS = ['Server', 'Validation', 'Project'] as const;

/** The onboarding wizard of App\Livewire\Boarding\Index. */
export default function Onboarding(props: OnboardingProps) {
    return (
        <main className="bg-background text-foreground flex min-h-screen items-start justify-center px-4 py-10">
            <Toaster />
            <div className="flex w-full max-w-3xl flex-col items-center gap-6">
                {props.step === 'welcome' ? <Welcome /> : null}
                {props.step === 'explanation' ? <Explanation /> : null}
                {props.step === 'select-server-type' ? <SelectServerType {...props} /> : null}
                {props.step === 'private-key' ? <PrivateKey {...props} /> : null}
                {props.step === 'create-private-key' ? <CreatePrivateKey {...props} /> : null}
                {props.step === 'create-server' ? <CreateServer {...props} /> : null}
                {props.step === 'validate-server' ? <ValidateServer {...props} /> : null}
                {props.step === 'create-project' ? <CreateProject {...props} /> : null}
                {props.step === 'create-resource' ? <CreateResource {...props} /> : null}

                {props.step !== 'welcome' && props.step !== 'create-resource' ? <FooterActions /> : null}
            </div>
        </main>
    );
}

function Welcome() {
    const items = [
        { icon: ServerIcon, title: 'Server connection', description: 'Connect through SSH to host your resources.' },
        { icon: Settings, title: 'Docker environment', description: 'Validate and configure the deployment runtime.' },
        { icon: Layers, title: 'Project structure', description: 'Create a project and its first environment.' },
    ];

    return (
        <>
            <header className="text-center">
                <h1 className="text-2xl font-semibold">Welcome to Coolify</h1>
                <p className="text-muted-foreground mt-1 text-[13px]">
                    Connect your first server and start deploying in minutes.
                </p>
            </header>

            <Card className="w-full py-0">
                <CardHeader className="border-b py-3">
                    <CardTitle className="text-[13px]">What you will set up</CardTitle>
                </CardHeader>
                <CardContent className="divide-border divide-y p-0">
                    {items.map((item) => (
                        <div key={item.title} className="flex min-h-14 items-center gap-3 px-4 py-3">
                            <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                <item.icon aria-hidden="true" className="size-4" />
                            </span>
                            <span className="min-w-0">
                                <span className="block text-[13px] font-semibold">{item.title}</span>
                                <span className="text-muted-foreground mt-0.5 block text-[11px]">
                                    {item.description}
                                </span>
                            </span>
                        </div>
                    ))}
                </CardContent>
            </Card>

            <div className="flex flex-col items-center gap-4">
                <Form action="/onboarding/explanation" method="post">
                    {({ processing }) => (
                        <Button type="submit" className="w-full justify-center sm:w-auto sm:min-w-36" disabled={processing}>
                            Continue
                        </Button>
                    )}
                </Form>
                <SupportRow>
                    <Form action="/onboarding/skip" method="post">
                        {({ processing }) => (
                            <FooterButton type="submit" icon={ArrowRight} disabled={processing}>
                                Skip setup
                            </FooterButton>
                        )}
                    </Form>
                </SupportRow>
            </div>
        </>
    );
}

function Explanation() {
    return (
        <>
            <Stepper current={0} />
            <StepCard
                title="Platform Overview"
                question="Coolify automates deployment and infrastructure management on your own servers. Deploy applications from Git, manage databases, and monitor everything without vendor lock-in."
                actions={
                    <Form action="/onboarding/explanation" method="post">
                        {({ processing }) => (
                            <Button type="submit" className="w-full justify-center lg:w-auto" disabled={processing}>
                                Continue
                            </Button>
                        )}
                    </Form>
                }
            >
                <p>
                    <strong>Automation:</strong> Coolify handles server configuration, Docker management, and
                    deployments automatically.
                </p>
                <p>
                    <strong>Self-hosted:</strong> All data and configurations live on your infrastructure. Works
                    offline except for external integrations.
                </p>
                <p>
                    <strong>Monitoring &amp; Alerts:</strong> Get real-time notifications via Discord, Telegram, Email,
                    and other platforms.
                </p>
            </StepCard>
        </>
    );
}

function SelectServerType({ createdServer, serverReachable, cloudProviders }: OnboardingProps) {
    return (
        <>
            <Stepper current={1} />
            <StepCard
                title="Choose Server Type"
                question="Select where to deploy your applications and databases. You can add more servers later."
                actions={
                    <div className="w-full space-y-6">
                        <section>
                            <h3 className="text-base font-semibold">Add a server</h3>
                            <p className="text-muted-foreground mb-3 text-sm">
                                Use this machine or connect a server you already manage.
                            </p>
                            <div className="grid w-full grid-cols-1 gap-4 lg:grid-cols-2">
                                <ServerChoice
                                    type="localhost"
                                    icon={ServerIcon}
                                    title="This machine"
                                    description="Deploy on the server running Coolify. Best for testing and single-server setups."
                                />
                                <ServerChoice
                                    type="remote"
                                    icon={Cloud}
                                    title="IP address or domain"
                                    description="Connect via SSH using a server IP address or domain."
                                />
                            </div>
                        </section>

                        {cloudProviders.length > 0 ? (
                            <section aria-labelledby="onboarding-provision">
                                <h3 id="onboarding-provision" className="text-base font-semibold">
                                    Provision a server
                                </h3>
                                <p className="text-muted-foreground mb-3 text-sm">
                                    Create a server with a cloud provider.
                                </p>
                                <div className="grid w-full grid-cols-1 gap-4 lg:grid-cols-2">
                                    {cloudProviders.map((provider) => (
                                        <Link
                                            key={provider.type}
                                            href={provider.href}
                                            className="bg-card hover:border-foreground/20 flex min-h-36 flex-col gap-4 rounded-[10px] border p-4 text-left shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                                        >
                                            <ProviderIcon type={provider.type} label="" className="size-10 shrink-0" />
                                            <span className="block">
                                                <span className="mb-1 block text-[14px] font-semibold">
                                                    {provider.label}
                                                </span>
                                                <span className="text-muted-foreground block text-sm">
                                                    {provider.description}
                                                </span>
                                            </span>
                                        </Link>
                                    ))}
                                </div>
                            </section>
                        ) : null}

                        {!serverReachable && createdServer ? (
                            <section
                                aria-labelledby="onboarding-unreachable"
                                className="border-destructive/40 rounded-lg border p-4"
                            >
                                <h3 id="onboarding-unreachable" className="text-lg font-bold">
                                    Server is not reachable
                                </h3>
                                <p className="mt-1 mb-4 text-sm">
                                    Please check the connection details below and correct them if they are incorrect.
                                </p>
                                <Form action="/onboarding/server/validate" method="post" className="flex flex-col gap-4">
                                    {({ processing }) => (
                                        <>
                                            <input type="hidden" name="server" value={createdServer.id} />
                                            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                                                <div className="flex flex-col gap-2">
                                                    <Label htmlFor="onboarding-port">Port</Label>
                                                    <Input
                                                        id="onboarding-port"
                                                        name="remoteServerPort"
                                                        type="number"
                                                        defaultValue={String(createdServer.port)}
                                                        placeholder="Default is 22"
                                                    />
                                                </div>
                                                <div className="flex flex-col gap-2">
                                                    <Label htmlFor="onboarding-user">User</Label>
                                                    <Input
                                                        id="onboarding-user"
                                                        name="remoteServerUser"
                                                        defaultValue={createdServer.user}
                                                        placeholder="Default is root"
                                                    />
                                                </div>
                                            </div>
                                            <p className="text-xs">
                                                Non-root user is experimental:{' '}
                                                <a
                                                    className="font-bold underline"
                                                    target="_blank"
                                                    rel="noreferrer"
                                                    href="https://coolify.io/docs/knowledge-base/server/non-root-user"
                                                >
                                                    docs
                                                </a>
                                            </p>
                                            <div className="flex flex-col gap-2">
                                                <Label htmlFor="onboarding-public-key">Current Public Key</Label>
                                                <textarea
                                                    id="onboarding-public-key"
                                                    readOnly
                                                    rows={3}
                                                    value={createdServer.publicKey}
                                                    className="border-input bg-muted rounded-md border px-3 py-2 font-mono text-xs"
                                                />
                                            </div>
                                            <Button type="submit" className="w-full justify-center" disabled={processing}>
                                                Check again
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            </section>
                        ) : null}
                    </div>
                }
            />
        </>
    );
}

function ServerChoice({
    type,
    icon: Icon,
    title,
    description,
}: {
    type: 'localhost' | 'remote';
    icon: typeof ServerIcon;
    title: string;
    description: string;
}) {
    return (
        <Form action="/onboarding/server-type" method="post">
            {({ processing }) => (
                <>
                    <input type="hidden" name="type" value={type} />
                    <Button
                        type="submit"
                        variant="outline"
                        disabled={processing}
                        className="hover:border-foreground/20 h-auto min-h-36 w-full flex-col items-start gap-4 p-4 text-left whitespace-normal"
                    >
                        <Icon aria-hidden="true" className="size-10" />
                        <span className="block">
                            <span className="mb-1 block text-[14px] font-semibold">{title}</span>
                            <span className="text-muted-foreground block text-sm font-normal">{description}</span>
                        </span>
                    </Button>
                </>
            )}
        </Form>
    );
}

function PrivateKey({ privateKeys, selectedPrivateKey }: OnboardingProps) {
    return (
        <>
            <Stepper current={2} />
            <StepCard
                title="SSH Authentication"
                question="Configure SSH key-based authentication for secure server access."
                actions={
                    <div className="w-full space-y-4">
                        {privateKeys.length > 0 ? (
                            <div className="rounded-[10px] border p-4">
                                <Form
                                    action="/onboarding/private-key/select"
                                    method="post"
                                    className="flex flex-col gap-3 sm:flex-row sm:items-end"
                                >
                                    {({ processing }) => (
                                        <>
                                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                                                <Label htmlFor="onboarding-existing-key">Existing SSH key</Label>
                                                <select
                                                    id="onboarding-existing-key"
                                                    name="selectedExistingPrivateKey"
                                                    defaultValue={selectedPrivateKey || privateKeys[0]?.id}
                                                    className="border-input bg-background h-9 w-full rounded-md border px-3 text-sm"
                                                >
                                                    {privateKeys.map((key) => (
                                                        <option key={key.id} value={key.id}>
                                                            {key.name}
                                                        </option>
                                                    ))}
                                                </select>
                                            </div>
                                            <Button type="submit" disabled={processing}>
                                                Use selected key
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            </div>
                        ) : null}

                        <div className="grid w-full grid-cols-1 gap-3 lg:grid-cols-2">
                            <KeyChoice type="own" icon={KeyRound} title="Use existing key" description="Paste a private key you already manage." />
                            <KeyChoice type="create" icon={Plus} title="Generate new key" description="Create an ED25519 key pair in Coolify." />
                        </div>
                    </div>
                }
            >
                <p>
                    <strong>SSH Key Authentication:</strong> Uses public-key cryptography for secure, password-less
                    server access.
                </p>
                <p>
                    <strong>Public Key Deployment:</strong> Add the public key to your server&apos;s{' '}
                    <code>~/.ssh/authorized_keys</code> file.
                </p>
                <p>
                    <strong>Key Generation:</strong> Coolify generates ED25519 keys by default for optimal security and
                    performance.
                </p>
            </StepCard>
        </>
    );
}

function KeyChoice({
    type,
    icon: Icon,
    title,
    description,
}: {
    type: 'own' | 'create';
    icon: typeof KeyRound;
    title: string;
    description: string;
}) {
    return (
        <Form action="/onboarding/private-key/type" method="post">
            {({ processing }) => (
                <>
                    <input type="hidden" name="privateKeyType" value={type} />
                    <Button
                        type="submit"
                        variant="outline"
                        disabled={processing}
                        className="hover:border-foreground/20 h-full min-h-28 w-full items-start justify-start gap-3 p-4 text-left whitespace-normal"
                    >
                        <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                            <Icon aria-hidden="true" className="size-4" />
                        </span>
                        <span className="min-w-0">
                            <span className="block text-[13px] font-semibold">{title}</span>
                            <span className="text-muted-foreground mt-0.5 block text-[12px] leading-5 font-normal">
                                {description}
                            </span>
                        </span>
                    </Button>
                </>
            )}
        </Form>
    );
}

function CreatePrivateKey({ privateKeyType, privateKeyName, privateKeyDescription, privateKey, publicKey }: OnboardingProps) {
    const generated = privateKeyType === 'create';

    return (
        <>
            <Stepper current={2} />
            <StepCard
                title="SSH Key Configuration"
                question="Configure your SSH key for server authentication."
                actions={
                    <Form action="/onboarding/private-key" method="post" className="flex w-full flex-col gap-4">
                        {({ errors, processing }) => (
                            <>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="onboarding-key-name">Key Name</Label>
                                    <Input
                                        id="onboarding-key-name"
                                        name="privateKeyName"
                                        defaultValue={privateKeyName}
                                        placeholder="e.g., production-server-key"
                                        required
                                        aria-invalid={errors.privateKeyName ? true : undefined}
                                    />
                                    {errors.privateKeyName ? (
                                        <p className="text-destructive text-xs">{errors.privateKeyName}</p>
                                    ) : null}
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="onboarding-key-description">Description</Label>
                                    <Input
                                        id="onboarding-key-description"
                                        name="privateKeyDescription"
                                        defaultValue={privateKeyDescription}
                                        placeholder="Optional: Note what this key is used for"
                                    />
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="onboarding-private-key">Private Key</Label>
                                    <textarea
                                        id="onboarding-private-key"
                                        name="privateKey"
                                        rows={8}
                                        required
                                        readOnly={generated}
                                        defaultValue={privateKey}
                                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                                        className="border-input bg-background rounded-md border px-3 py-2 font-mono text-xs"
                                    />
                                    {errors.privateKey ? (
                                        <p className="text-destructive text-xs">{errors.privateKey}</p>
                                    ) : null}
                                </div>
                                {generated ? (
                                    <>
                                        <div className="flex flex-col gap-2">
                                            <Label htmlFor="onboarding-public-key-field">Public Key</Label>
                                            <textarea
                                                id="onboarding-public-key-field"
                                                rows={3}
                                                readOnly
                                                value={publicKey}
                                                className="border-input bg-muted rounded-md border px-3 py-2 font-mono text-xs"
                                            />
                                        </div>
                                        <div className="bg-warning/10 border-warning rounded-lg border p-4">
                                            <p className="text-warning mb-1 font-bold">Action Required</p>
                                            <p className="text-sm">
                                                Copy the public key above and add it to your server&apos;s{' '}
                                                <code>~/.ssh/authorized_keys</code> file.
                                            </p>
                                        </div>
                                    </>
                                ) : null}
                                <Button type="submit" className="w-full lg:w-auto" disabled={processing}>
                                    Save SSH Key
                                </Button>
                            </>
                        )}
                    </Form>
                }
            >
                <p>
                    <strong>Key Storage:</strong> Private keys are encrypted at rest in Coolify&apos;s database.
                </p>
                <p>
                    <strong>Public Key Distribution:</strong> Deploy the public key to{' '}
                    <code>~/.ssh/authorized_keys</code> on your target server for the specified user.
                </p>
                <p>
                    <strong>Key Format:</strong> Supports ED25519, ECDSA, and RSA (2048 bits or more) key types in
                    OpenSSH format.
                </p>
            </StepCard>
        </>
    );
}

function CreateServer({ remoteServer, selectedPrivateKey }: OnboardingProps) {
    return (
        <>
            <Stepper current={2} />
            <StepCard
                title="Server Configuration"
                question="Provide connection details for your remote server."
                actions={
                    <Form action="/onboarding/server" method="post" className="flex w-full flex-col gap-4">
                        {({ errors, processing }) => (
                            <>
                                <input type="hidden" name="selectedExistingPrivateKey" value={selectedPrivateKey} />
                                <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="onboarding-server-name">Server Name</Label>
                                        <Input
                                            id="onboarding-server-name"
                                            name="remoteServerName"
                                            defaultValue={remoteServer.name}
                                            placeholder="e.g., production-app-server"
                                            required
                                            aria-invalid={errors.remoteServerName ? true : undefined}
                                        />
                                        {errors.remoteServerName ? (
                                            <p className="text-destructive text-xs">{errors.remoteServerName}</p>
                                        ) : null}
                                    </div>
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="onboarding-server-host">IP Address/Hostname</Label>
                                        <Input
                                            id="onboarding-server-host"
                                            name="remoteServerHost"
                                            defaultValue={remoteServer.host}
                                            placeholder="IP address or hostname"
                                            required
                                            aria-invalid={errors.remoteServerHost ? true : undefined}
                                        />
                                        {errors.remoteServerHost ? (
                                            <p className="text-destructive text-xs">{errors.remoteServerHost}</p>
                                        ) : null}
                                    </div>
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="onboarding-server-description">Description</Label>
                                    <Input
                                        id="onboarding-server-description"
                                        name="remoteServerDescription"
                                        defaultValue={remoteServer.description}
                                        placeholder="Optional: Note what this server hosts"
                                    />
                                </div>
                                <fieldset className="flex flex-col gap-4">
                                    <legend className="mb-1 text-sm font-medium">Advanced Settings</legend>
                                    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                                        <div className="flex flex-col gap-2">
                                            <Label htmlFor="onboarding-server-port">SSH Port</Label>
                                            <Input
                                                id="onboarding-server-port"
                                                name="remoteServerPort"
                                                type="number"
                                                defaultValue={String(remoteServer.port)}
                                                placeholder="Default: 22"
                                                aria-invalid={errors.remoteServerPort ? true : undefined}
                                            />
                                            {errors.remoteServerPort ? (
                                                <p className="text-destructive text-xs">{errors.remoteServerPort}</p>
                                            ) : null}
                                        </div>
                                        <div className="flex flex-col gap-2">
                                            <Label htmlFor="onboarding-server-user">SSH User</Label>
                                            <Input
                                                id="onboarding-server-user"
                                                name="remoteServerUser"
                                                defaultValue={remoteServer.user}
                                                placeholder="Default: root"
                                                aria-invalid={errors.remoteServerUser ? true : undefined}
                                            />
                                            {errors.remoteServerUser ? (
                                                <p className="text-destructive text-xs">{errors.remoteServerUser}</p>
                                            ) : null}
                                        </div>
                                    </div>
                                </fieldset>
                                <Button type="submit" className="w-full lg:w-auto" disabled={processing}>
                                    Validate Connection
                                </Button>
                            </>
                        )}
                    </Form>
                }
            />
        </>
    );
}

function ValidateServer({ createdServer, minDockerVersion, validation }: OnboardingProps) {
    const checkpoints = [
        { icon: KeyRound, title: 'Test SSH connection', description: 'Verify key-based authentication' },
        { icon: ServerIcon, title: 'Check OS compatibility', description: 'Verify supported Linux distribution' },
        {
            icon: Layers,
            title: 'Install Docker Engine',
            description: `Auto-install if version ${minDockerVersion}+ not found`,
        },
        { icon: Globe, title: 'Configure network', description: 'Set up Docker networks and proxy' },
    ];
    const serverId = createdServer?.id ?? 0;
    const running = validation.status === 'running';

    // The job writes the activity while it installs. Reload only its state, so the page notices the end.
    useEffect(() => {
        if (!running) {
            return;
        }
        const timer = window.setInterval(() => {
            router.reload({ only: ['validation'] });
        }, 2000);

        return () => {
            window.clearInterval(timer);
        };
    }, [running]);

    // A validated server moves on to the project step, as refreshBoardingIndex does in the PHP component.
    useEffect(() => {
        if (validation.status === 'finished') {
            router.post('/onboarding/server/continue', { server: serverId });
        }
    }, [validation.status, serverId]);

    return (
        <>
            <Stepper current={2} />
            <StepCard
                title="Server Validation"
                question={`Coolify will automatically install Docker ${minDockerVersion}+ if not present.`}
                actions={
                    <div className="flex w-full flex-col gap-4">
                        <ul aria-label="Validation checkpoints" className="divide-border divide-y rounded-[10px] border">
                            {checkpoints.map((checkpoint) => (
                                <li key={checkpoint.title} className="flex items-center gap-3 px-4 py-3">
                                    <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                        <checkpoint.icon aria-hidden="true" className="size-4" />
                                    </span>
                                    <span className="min-w-0">
                                        <span className="block text-[13px] font-semibold">{checkpoint.title}</span>
                                        <span className="text-muted-foreground mt-0.5 block text-[11px]">
                                            {checkpoint.description}
                                        </span>
                                    </span>
                                </li>
                            ))}
                        </ul>

                        {validation.activityId !== null ? (
                            <section
                                aria-label="Server validation"
                                data-validation-status={validation.status}
                                className="flex flex-col gap-3 rounded-[10px] border p-4"
                            >
                                <ActivityMonitor activityId={validation.activityId} header="Server validation logs" />
                                {validation.status === 'running' ? (
                                    <p role="status" className="text-muted-foreground text-[12px]">
                                        Validating the server. Installing Docker can take a few minutes.
                                    </p>
                                ) : null}
                                {validation.status === 'finished' ? (
                                    <p role="status" className="text-[12px] font-medium">
                                        Server validated. Opening the project step...
                                    </p>
                                ) : null}
                                {validation.status === 'failed' ? (
                                    <p
                                        role="alert"
                                        className="border-destructive/40 text-destructive rounded-md border px-3 py-2 text-[12px] break-words"
                                    >
                                        {validation.message === '' ? 'The validation failed.' : validation.message}
                                    </p>
                                ) : null}
                                {validation.status === 'failed' && createdServer ? (
                                    <Link
                                        href={`/onboarding?step=select-server-type&selectedServerType=remote&selectedExistingServer=${createdServer.id}&reachable=0`}
                                        className="text-muted-foreground hover:text-foreground self-start text-[12px] underline"
                                    >
                                        Change the SSH port or user
                                    </Link>
                                ) : null}
                            </section>
                        ) : null}

                        {validation.status === 'finished' ? (
                            <Form action="/onboarding/server/continue" method="post">
                                {({ processing }) => (
                                    <>
                                        <input type="hidden" name="server" value={serverId} />
                                        <Button type="submit" className="w-full justify-center" disabled={processing}>
                                            Continue
                                        </Button>
                                    </>
                                )}
                            </Form>
                        ) : (
                            <Form action="/onboarding/server/install" method="post">
                                {({ processing }) => (
                                    <>
                                        <input type="hidden" name="server" value={serverId} />
                                        <Button
                                            type="submit"
                                            className="w-full justify-center"
                                            disabled={processing || running}
                                        >
                                            {running ? 'Validating...' : validation.status === 'failed' ? 'Try again' : 'Start validation'}
                                        </Button>
                                    </>
                                )}
                            </Form>
                        )}
                    </div>
                }
            >
                <p>
                    <strong>Automated Setup:</strong> Coolify installs Docker Engine, Docker Compose, and configures
                    system requirements automatically.
                </p>
                <p>
                    <strong>Version Requirements:</strong> Minimum Docker Engine {minDockerVersion}.x required.{' '}
                    <a className="hover:text-primary underline" target="_blank" rel="noreferrer" href="https://docs.docker.com/engine/install/#server">
                        Manual installation guide
                    </a>
                </p>
                <p>
                    <strong>System Configuration:</strong> Sets up Docker networks, proxy configuration, and resource
                    monitoring.
                </p>
            </StepCard>
        </>
    );
}

function CreateProject({ projects, selectedProject, createdServer }: OnboardingProps) {
    return (
        <>
            <Stepper current={3} />
            <StepCard
                title="Project Setup"
                question={
                    projects.length > 0
                        ? 'You have existing projects. Select one or create a new project to organize your resources.'
                        : 'Create your first project to organize applications, databases, and services.'
                }
                actions={
                    <div className="w-full space-y-4">
                        <Form action="/onboarding/project" method="post">
                            {({ processing }) => (
                                <>
                                    <input type="hidden" name="server" value={createdServer?.id ?? 0} />
                                    <Button type="submit" className="w-full justify-center" disabled={processing}>
                                        Create &quot;My First Project&quot;
                                    </Button>
                                </>
                            )}
                        </Form>

                        {projects.length > 0 ? (
                            <div className="space-y-3">
                                <p className="text-muted-foreground text-center text-sm">Or use existing</p>
                                <Form
                                    action="/onboarding/project/select"
                                    method="post"
                                    className="flex flex-col gap-3 sm:flex-row sm:items-end"
                                >
                                    {({ processing }) => (
                                        <>
                                            <input type="hidden" name="server" value={createdServer?.id ?? 0} />
                                            <div className="flex min-w-0 flex-1 flex-col gap-2">
                                                <Label htmlFor="onboarding-existing-project">Existing project</Label>
                                                <select
                                                    id="onboarding-existing-project"
                                                    name="selectedProject"
                                                    defaultValue={selectedProject || projects[0]?.id}
                                                    className="border-input bg-background h-9 w-full rounded-md border px-3 text-sm"
                                                >
                                                    {projects.map((project) => (
                                                        <option key={project.id} value={project.id}>
                                                            {project.name}
                                                        </option>
                                                    ))}
                                                </select>
                                            </div>
                                            <Button type="submit" disabled={processing}>
                                                Use selected project
                                            </Button>
                                        </>
                                    )}
                                </Form>
                            </div>
                        ) : null}
                    </div>
                }
            />
        </>
    );
}

function CreateResource({ createdServer, createdProject }: OnboardingProps) {
    return (
        <>
            <Stepper current={3} />
            <header className="text-center">
                <span className="mx-auto mb-4 flex size-12 items-center justify-center rounded-[10px] border border-emerald-500/25 bg-emerald-500/10 text-emerald-600">
                    <CheckCircle2 aria-hidden="true" className="size-6" />
                </span>
                <h1 className="text-2xl font-semibold">Setup complete</h1>
                <p className="text-muted-foreground mt-1 text-[13px]">
                    Your server is connected and ready. Start deploying your first resource.
                </p>
            </header>

            <Card className="w-full gap-0 py-0">
                <CardHeader className="border-b py-2.5">
                    <CardTitle className="text-[10px] font-semibold tracking-[0.08em] uppercase">
                        What&apos;s configured
                    </CardTitle>
                </CardHeader>
                <CardContent className="divide-border divide-y p-0">
                    <ConfiguredItem
                        title={`Server: ${createdServer?.name ?? ''}`}
                        description={createdServer?.ip ?? ''}
                    />
                    <ConfiguredItem
                        title={`Project: ${createdProject?.name ?? ''}`}
                        description="Production environment ready"
                    />
                    <ConfiguredItem title="Docker Engine" description="Installed and running" />
                </CardContent>
            </Card>

            <div className="flex flex-col items-center gap-4">
                <Form action="/onboarding/resource" method="post">
                    {({ processing }) => (
                        <>
                            <input type="hidden" name="server" value={createdServer?.id ?? 0} />
                            <input type="hidden" name="project" value={createdProject?.id ?? 0} />
                            <Button type="submit" className="justify-center px-6" disabled={processing}>
                                Deploy your first resource
                            </Button>
                        </>
                    )}
                </Form>
                <SupportRow>
                    <Form action="/onboarding/skip" method="post">
                        {({ processing }) => (
                            <FooterButton type="submit" icon={ArrowRight} disabled={processing}>
                                Go to dashboard
                            </FooterButton>
                        )}
                    </Form>
                </SupportRow>
            </div>
        </>
    );
}

function ConfiguredItem({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex items-center gap-3 px-4 py-3">
            <CheckCircle2 aria-hidden="true" className="size-4 shrink-0 text-emerald-600" />
            <span className="min-w-0">
                <span className="block text-[13px] font-semibold">{title}</span>
                <span className="text-muted-foreground mt-0.5 block text-[11px]">{description}</span>
            </span>
        </div>
    );
}

function Stepper({ current }: { current: number }) {
    return (
        <ol aria-label="Onboarding progress" className="flex w-full max-w-md items-center gap-2">
            {STEPS.map((label, index) => {
                const finished = index + 1 < current;
                const active = index + 1 === current;

                return (
                    <li key={label} className="flex flex-1 items-center gap-2">
                        <span
                            className={cn(
                                'flex size-6 shrink-0 items-center justify-center rounded-full border text-[11px] font-semibold',
                                active && 'border-primary bg-primary text-primary-foreground',
                                finished && 'border-primary text-primary',
                                !active && !finished && 'text-muted-foreground',
                            )}
                        >
                            {finished ? <CheckCircle2 aria-hidden="true" className="size-3.5" /> : index + 1}
                        </span>
                        <span
                            className={cn(
                                'text-[12px] font-medium',
                                active ? 'text-foreground' : 'text-muted-foreground',
                            )}
                        >
                            {label}
                        </span>
                        {index < STEPS.length - 1 ? <span aria-hidden="true" className="bg-border h-px flex-1" /> : null}
                    </li>
                );
            })}
        </ol>
    );
}

function StepCard({
    title,
    question,
    children,
    actions,
}: {
    title: string;
    question: string;
    children?: ReactNode;
    actions: ReactNode;
}) {
    return (
        <Card className="w-full">
            <CardHeader>
                <h2 className="text-base font-semibold">{title}</h2>
                <CardDescription>{question}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
                {children ? <div className="text-muted-foreground flex flex-col gap-2 text-sm">{children}</div> : null}
                {actions}
            </CardContent>
        </Card>
    );
}

function SupportRow({ children, restart = false }: { children: ReactNode; restart?: boolean }) {
    const [helpOpen, setHelpOpen] = useState(false);

    return (
        <>
            <div className="bg-muted/50 inline-flex flex-wrap items-center justify-center gap-0.5 rounded-lg border p-0.5">
                {children}
                {restart ? (
                    <Form action="/onboarding/restart" method="post">
                        {({ processing }) => (
                            <FooterButton type="submit" icon={RotateCcw} disabled={processing}>
                                Restart
                            </FooterButton>
                        )}
                    </Form>
                ) : null}
                <FooterButton type="button" icon={MessageSquare} onClick={() => setHelpOpen(true)}>
                    Contact support
                </FooterButton>
            </div>
            <HelpDialog open={helpOpen} onOpenChange={setHelpOpen} />
        </>
    );
}

function FooterActions() {
    return (
        <div className="mx-auto flex w-full max-w-3xl flex-col items-center gap-3">
            <SupportRow restart>
                <Form action="/onboarding/skip" method="post">
                    {({ processing }) => (
                        <FooterButton type="submit" icon={ArrowRight} disabled={processing}>
                            Skip setup
                        </FooterButton>
                    )}
                </Form>
            </SupportRow>
        </div>
    );
}

function FooterButton({
    icon: Icon,
    children,
    className,
    ...props
}: { icon: typeof ArrowRight; children: ReactNode } & ComponentProps<typeof Button>) {
    return (
        <Button
            variant="ghost"
            size="sm"
            className={cn('text-muted-foreground gap-1.5 text-[12px]', className)}
            {...props}
        >
            <Icon aria-hidden="true" className="size-3.5 shrink-0" />
            {children}
        </Button>
    );
}
