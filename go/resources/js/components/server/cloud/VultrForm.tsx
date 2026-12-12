import { useForm } from '@inertiajs/react';
import { useEffect, useMemo, useState, type FormEvent } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';

import { CloudInitSection } from './CloudInitSection';
import { CloudSelect } from './CloudSelect';
import { CheckField, FieldError, LimitReached, SummaryChips, TextField } from './CloudFormShared';
import { ImageScanningSection } from './ImageScanningSection';
import { MultiPicker } from './MultiPicker';
import { PrivateKeyPicker } from './PrivateKeyPicker';
import { orderUrl, type Choice, type CloudFormProps } from './types';

export interface VultrCatalog {
    error: string;
    regions: Choice[];
    plans: { id: string; label: string; price: string; locations: string[] }[];
    systems: { id: number; label: string }[];
    sshKeys: Choice[];
}

const reloadOnly = ['privateKeys', 'selectedKeyId'];

export function VultrForm({
    catalog,
    provider,
    token,
    limitReached,
    privateKeys,
    selectedKeyId,
    canCreateKey,
    scripts,
    defaultName,
    scanImages,
    fromOnboarding,
}: CloudFormProps & { catalog: VultrCatalog }) {
    const [cloudInitOpen, setCloudInitOpen] = useState(false);
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const form = useForm({
        server_name: defaultName,
        region: '',
        plan: '',
        os_id: '',
        private_key_id: selectedKeyId,
        vultr_ssh_key_ids: [] as string[],
        enable_ipv6: true,
        disable_public_ipv4: false,
        cloud_init_script: '',
        cloud_init_script_id: null as number | null,
        save_cloud_init_script: false,
        cloud_init_script_name: '',
        scan_images: scanImages ? 'on' : 'off',
    });
    const { data, setData, errors } = form;

    useEffect(() => {
        if (pickedKey === null) {
            setData('private_key_id', selectedKeyId);
        }
    }, [pickedKey, selectedKeyId]);

    /** A plan without locations is sold in every region. */
    const plans = useMemo(
        () =>
            catalog.plans
                .filter(
                    (plan) =>
                        data.region === '' || plan.locations.length === 0 || plan.locations.includes(data.region),
                )
                .map((plan) => ({ value: plan.id, label: plan.label })),
        [catalog.plans, data.region],
    );
    const price = catalog.plans.find((plan) => plan.id === data.plan)?.price;
    const cloudInit = cloudInitOpen || data.cloud_init_script !== '' || data.cloud_init_script_id !== null;

    const summary = [
        data.vultr_ssh_key_ids.length > 0 &&
            `${data.vultr_ssh_key_ids.length} extra SSH ${data.vultr_ssh_key_ids.length === 1 ? 'key' : 'keys'}`,
        !data.enable_ipv6 && 'IPv6 disabled',
        data.disable_public_ipv4 && 'Public IPv4 disabled',
        cloudInit && 'Cloud-init',
    ].filter((item): item is string => typeof item === 'string');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.transform((current) => ({
            ...current,
            os_id: current.os_id === '' ? null : Number(current.os_id),
        }));
        form.post(orderUrl(provider, token, fromOnboarding), {
            preserveScroll: true,
        });
    };

    return (
        <form onSubmit={submit} className="flex flex-col gap-6">
            <SettingsSection
                title="Vultr server"
                description="Choose the region, plan, operating system, and Coolify SSH key."
                actions={
                    <Button type="submit" disabled={form.processing || limitReached || data.private_key_id === 0}>
                        Buy and create
                        {price ? <span className="opacity-70">· {price}/mo</span> : null}
                    </Button>
                }
            >
                <div className="flex flex-col gap-4">
                    {limitReached ? <LimitReached /> : null}
                    <div className="grid gap-4 lg:grid-cols-2">
                        <div className="lg:col-span-2">
                            <TextField
                                id="server-name"
                                label="Server name"
                                value={data.server_name}
                                onChange={(value) => setData('server_name', value)}
                                helper="A friendly name shown in Coolify."
                                error={errors.server_name}
                            />
                        </div>
                        <CloudSelect
                            id="vultr-region"
                            label="Region"
                            value={data.region}
                            placeholder="Select a region"
                            options={catalog.regions}
                            onChange={(value) => setData((current) => ({ ...current, region: value, plan: '' }))}
                            error={errors.region}
                        />
                        <CloudSelect
                            id="vultr-plan"
                            label="Plan"
                            value={data.plan}
                            placeholder="Select a plan"
                            disabled={data.region === ''}
                            options={plans}
                            onChange={(value) => setData('plan', value)}
                            error={errors.plan}
                        />
                        <CloudSelect
                            id="vultr-os"
                            label="Operating system"
                            value={data.os_id}
                            placeholder="Select an operating system"
                            options={catalog.systems.map((system) => ({
                                value: String(system.id),
                                label: system.label,
                            }))}
                            onChange={(value) => setData('os_id', value)}
                            error={errors.os_id}
                        />
                        <div className="min-w-0">
                            <PrivateKeyPicker
                                privateKeys={privateKeys}
                                value={data.private_key_id}
                                onChange={(id) => {
                                    setPickedKey(id);
                                    setData('private_key_id', id);
                                }}
                                canCreateKey={canCreateKey}
                                error={errors.private_key_id}
                                reloadOnly={reloadOnly}
                            />
                            <p className="text-muted-foreground mt-1 text-[11px]">
                                This key is added to the Vultr server automatically.
                            </p>
                        </div>
                    </div>
                </div>
            </SettingsSection>

            <SettingsSection title="Advanced options" description="Provider SSH keys, networking, and cloud-init.">
                <SummaryChips items={summary} />
                <div className="flex flex-col gap-4">
                    <MultiPicker
                        id="vultr-ssh-keys"
                        label="Extra SSH keys"
                        helper="Existing keys from the Vultr account."
                        options={catalog.sshKeys}
                        selected={data.vultr_ssh_key_ids}
                        onChange={(selected) => setData('vultr_ssh_key_ids', selected)}
                        parse={String}
                        searchPlaceholder="Search SSH keys…"
                        emptyText="No account keys found"
                    />
                    <div className="grid items-start justify-items-start gap-3 lg:grid-cols-2">
                        <CheckField
                            label="Enable IPv6"
                            checked={data.enable_ipv6}
                            onChange={(checked) => setData('enable_ipv6', checked)}
                        />
                        <CheckField
                            label="Disable public IPv4"
                            checked={data.disable_public_ipv4}
                            onChange={(checked) => setData('disable_public_ipv4', checked)}
                        />
                    </div>
                    <FieldError message={errors.enable_ipv6} />
                    <div className="border-t pt-4">
                        <CloudInitSection
                            open={cloudInit}
                            onOpen={() => setCloudInitOpen(true)}
                            scripts={scripts}
                            values={data}
                            errors={{
                                cloud_init_script: errors.cloud_init_script,
                                cloud_init_script_name: errors.cloud_init_script_name,
                            }}
                            onChange={(values) => setData((current) => ({ ...current, ...values }))}
                            onClear={() => {
                                setCloudInitOpen(false);
                                setData((current) => ({
                                    ...current,
                                    cloud_init_script: '',
                                    cloud_init_script_id: null,
                                    cloud_init_script_name: '',
                                    save_cloud_init_script: false,
                                }));
                            }}
                        />
                    </div>
                </div>
            </SettingsSection>

            <ImageScanningSection value={data.scan_images} onChange={(value) => setData('scan_images', value)} />
        </form>
    );
}
