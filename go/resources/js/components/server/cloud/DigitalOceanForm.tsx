import { useForm } from '@inertiajs/react';
import { useEffect, useMemo, useState, type FormEvent } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';

import { CloudInitSection } from './CloudInitSection';
import { CloudSelect } from './CloudSelect';
import { LimitReached, SummaryChips, TextField } from './CloudFormShared';
import { ImageScanningSection } from './ImageScanningSection';
import { MultiPicker } from './MultiPicker';
import { PrivateKeyPicker } from './PrivateKeyPicker';
import type { Choice, CloudFormProps } from './types';

export interface DigitalOceanCatalog {
    error: string;
    regions: Choice[];
    sizes: { slug: string; label: string; price: string; regions: string[] }[];
    images: { value: string; label: string; regions: string[] }[];
    sshKeys: Choice[];
}

const reloadOnly = ['privateKeys', 'selectedKeyId'];

export function DigitalOceanForm({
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
}: CloudFormProps & { catalog: DigitalOceanCatalog }) {
    const [cloudInitOpen, setCloudInitOpen] = useState(false);
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const form = useForm({
        server_name: defaultName,
        region: '',
        size: '',
        image: '',
        private_key_id: selectedKeyId,
        digitalocean_ssh_key_ids: [] as number[],
        enable_ipv6: true,
        monitoring: true,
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

    const sizes = useMemo(
        () =>
            catalog.sizes
                .filter((size) => data.region === '' || size.regions.includes(data.region))
                .map((size) => ({ value: size.slug, label: size.label })),
        [catalog.sizes, data.region],
    );
    const images = useMemo(
        () =>
            catalog.images
                .filter((image) => data.region === '' || image.regions.includes(data.region))
                .map((image) => ({ value: image.value, label: image.label })),
        [catalog.images, data.region],
    );
    const price = catalog.sizes.find((size) => size.slug === data.size)?.price;

    const summary = [
        data.digitalocean_ssh_key_ids.length > 0 &&
            `${data.digitalocean_ssh_key_ids.length} extra SSH ${data.digitalocean_ssh_key_ids.length === 1 ? 'key' : 'keys'}`,
        !data.enable_ipv6 && 'IPv4 only',
        !data.monitoring && 'Monitoring off',
        (cloudInitOpen || data.cloud_init_script !== '' || data.cloud_init_script_id !== null) && 'Cloud-init',
    ].filter((item): item is string => typeof item === 'string');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post(`/servers/new/${provider.type}/${token.uuid}`, {
            preserveScroll: true,
        });
    };

    return (
        <form onSubmit={submit} className="flex flex-col gap-6">
            <SettingsSection
                title="DigitalOcean Droplet"
                description="Choose the region, size, image, and Coolify SSH key."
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
                            id="do-region"
                            label="Region"
                            value={data.region}
                            placeholder="Select a region"
                            options={catalog.regions}
                            onChange={(value) =>
                                setData((current) => ({
                                    ...current,
                                    region: value,
                                    size: '',
                                    image: '',
                                }))
                            }
                            error={errors.region}
                        />
                        <CloudSelect
                            id="do-size"
                            label="Size"
                            value={data.size}
                            placeholder="Select a size"
                            disabled={data.region === ''}
                            options={sizes}
                            onChange={(value) =>
                                setData((current) => ({
                                    ...current,
                                    size: value,
                                    image: '',
                                }))
                            }
                            error={errors.size}
                        />
                        <CloudSelect
                            id="do-image"
                            label="Image"
                            value={data.image}
                            placeholder="Select an image"
                            disabled={data.size === ''}
                            options={images}
                            onChange={(value) => setData('image', value)}
                            error={errors.image}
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
                                This key is added to the Droplet automatically.
                            </p>
                        </div>
                    </div>
                </div>
            </SettingsSection>

            <SettingsSection
                title="Advanced options"
                description="Provider SSH keys, networking, monitoring, and cloud-init."
            >
                <SummaryChips items={summary} />
                <div className="flex flex-col gap-4">
                    <MultiPicker
                        id="do-ssh-keys"
                        label="Extra SSH keys"
                        helper="Existing keys from the DigitalOcean account."
                        options={catalog.sshKeys}
                        selected={data.digitalocean_ssh_key_ids}
                        onChange={(selected) => setData('digitalocean_ssh_key_ids', selected)}
                        searchPlaceholder="Search SSH keys…"
                        emptyText="No account keys found"
                    />
                    <div className="grid justify-items-start gap-3 lg:grid-cols-2">
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={data.enable_ipv6}
                                onCheckedChange={(checked) => setData('enable_ipv6', checked === true)}
                            />
                            Enable IPv6
                        </label>
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={data.monitoring}
                                onCheckedChange={(checked) => setData('monitoring', checked === true)}
                            />
                            Enable DigitalOcean monitoring
                        </label>
                    </div>
                    <div className="border-t pt-4">
                        <CloudInitSection
                            open={cloudInitOpen || data.cloud_init_script !== '' || data.cloud_init_script_id !== null}
                            onOpen={() => setCloudInitOpen(true)}
                            scripts={scripts}
                            values={data}
                            errors={{
                                cloud_init_script: errors.cloud_init_script,
                                cloud_init_script_name: errors.cloud_init_script_name,
                            }}
                            onChange={(values) =>
                                setData((current) => ({
                                    ...current,
                                    ...values,
                                }))
                            }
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
