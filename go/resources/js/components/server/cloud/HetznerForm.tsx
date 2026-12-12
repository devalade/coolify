import { useForm } from '@inertiajs/react';
import { useEffect, useMemo, useState, type FormEvent } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';

import { CloudInitSection } from './CloudInitSection';
import { CloudSelect } from './CloudSelect';
import { FieldError, LimitReached, SummaryChips, TextField } from './CloudFormShared';
import { ImageScanningSection } from './ImageScanningSection';
import { MultiPicker } from './MultiPicker';
import { PrivateKeyPicker } from './PrivateKeyPicker';
import type { Choice, CloudFormProps } from './types';

export interface HetznerCatalog {
    error: string;
    locations: { name: string; label: string; networkZone: string }[];
    serverTypes: {
        name: string;
        label: string;
        architecture: string;
        price: string;
        backupPrice: string;
        locations: { name: string; available: boolean }[];
    }[];
    images: { id: number; label: string; architecture: string }[];
    sshKeys: Choice[];
    firewalls: Choice[];
    networks: { id: number; name: string; ipRange: string; zones: string[] }[];
}

/** A private network attaches when it has a subnet in the network zone of the location. */
const networkFits = (network: { zones: string[] }, zone: string) => zone === '' || network.zones.includes(zone);

const reloadOnly = ['privateKeys', 'selectedKeyId'];

export function HetznerForm({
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
}: CloudFormProps & { catalog: HetznerCatalog }) {
    const [cloudInitOpen, setCloudInitOpen] = useState(false);
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const form = useForm({
        server_name: defaultName,
        location: '',
        server_type: '',
        image: '',
        private_key_id: selectedKeyId,
        hetzner_ssh_key_ids: [] as number[],
        hetzner_firewall_ids: [] as number[],
        hetzner_network_ids: [] as number[],
        enable_ipv4: true,
        enable_ipv6: true,
        enable_backups: false,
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

    const zoneOf = (name: string) => catalog.locations.find((item) => item.name === name)?.networkZone ?? '';
    const serverTypes = useMemo(
        () =>
            catalog.serverTypes
                .filter((type) => type.locations.some((item) => item.name === data.location))
                .map((type) => {
                    const stock = type.locations.find((item) => item.name === data.location);
                    const outOfStock = stock?.available === false;

                    return {
                        value: type.name,
                        label: outOfStock ? `${type.label} · Out of stock` : type.label,
                        disabled: outOfStock,
                        outOfStock,
                    };
                })
                .sort((a, b) => Number(a.outOfStock) - Number(b.outOfStock)),
        [catalog.serverTypes, data.location],
    );
    const selectedType = catalog.serverTypes.find((type) => type.name === data.server_type);
    const images = catalog.images
        .filter((image) => !selectedType || image.architecture === selectedType.architecture)
        .map((image) => ({ value: String(image.id), label: image.label }));
    const networks = catalog.networks.filter((network) => networkFits(network, zoneOf(data.location)));

    const summary = [
        data.hetzner_ssh_key_ids.length > 0 &&
            `${data.hetzner_ssh_key_ids.length} extra SSH ${data.hetzner_ssh_key_ids.length === 1 ? 'key' : 'keys'}`,
        data.hetzner_firewall_ids.length > 0 &&
            `${data.hetzner_firewall_ids.length} ${data.hetzner_firewall_ids.length === 1 ? 'firewall' : 'firewalls'}`,
        data.hetzner_network_ids.length > 0 &&
            `${data.hetzner_network_ids.length} private ${data.hetzner_network_ids.length === 1 ? 'network' : 'networks'}`,
        data.enable_backups && 'Backups on',
        (!data.enable_ipv4 || !data.enable_ipv6) &&
            ([data.enable_ipv4 && 'IPv4', data.enable_ipv6 && 'IPv6'].filter(Boolean).join(' + ') || 'No public IP'),
        (cloudInitOpen || data.cloud_init_script !== '' || data.cloud_init_script_id !== null) && 'Cloud-init',
    ].filter((item): item is string => typeof item === 'string');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.transform((current) => ({
            ...current,
            image: current.image === '' ? null : Number(current.image),
        }));
        form.post(`/servers/new/${provider.type}/${token.uuid}`, {
            preserveScroll: true,
        });
    };

    const cloudInitErrors = {
        cloud_init_script: errors.cloud_init_script,
        cloud_init_script_name: errors.cloud_init_script_name,
        cloud_init_script_id: errors.cloud_init_script_id,
        save_cloud_init_script: errors.save_cloud_init_script,
    };

    return (
        <form onSubmit={submit} className="flex flex-col gap-6">
            <SettingsSection
                title="Hetzner server"
                description="Choose the location, hardware, operating system, and Coolify SSH key."
                actions={
                    <Button type="submit" disabled={form.processing || limitReached || data.private_key_id === 0}>
                        Buy and create
                        {selectedType?.price ? <span className="opacity-70">· {selectedType.price}/mo</span> : null}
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
                            id="hetzner-location"
                            label="Location"
                            value={data.location}
                            placeholder="Select a location"
                            options={catalog.locations.map((item) => ({
                                value: item.name,
                                label: item.label,
                            }))}
                            onChange={(value) =>
                                setData((current) => ({
                                    ...current,
                                    location: value,
                                    server_type: '',
                                    image: '',
                                    hetzner_network_ids: current.hetzner_network_ids.filter((id) =>
                                        catalog.networks.some(
                                            (network) => network.id === id && networkFits(network, zoneOf(value)),
                                        ),
                                    ),
                                }))
                            }
                            error={errors.location}
                        />
                        <CloudSelect
                            id="hetzner-server-type"
                            label="Server type"
                            value={data.server_type}
                            placeholder="Select a server type"
                            disabled={data.location === ''}
                            options={serverTypes}
                            onChange={(value) =>
                                setData((current) => ({
                                    ...current,
                                    server_type: value,
                                    image: '',
                                }))
                            }
                            error={errors.server_type}
                        />
                        <CloudSelect
                            id="hetzner-image"
                            label="Image"
                            value={data.image}
                            placeholder="Select an image"
                            disabled={data.server_type === ''}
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
                                This key is added to the Hetzner server automatically.
                            </p>
                        </div>
                    </div>
                </div>
            </SettingsSection>

            <SettingsSection
                title="Advanced options"
                description="Provider SSH keys, networking, backups, and cloud-init."
            >
                <SummaryChips items={summary} />
                <div className="flex flex-col gap-4">
                    <MultiPicker
                        id="hetzner-ssh-keys"
                        label="Extra SSH keys"
                        helper="Existing keys from the Hetzner account."
                        options={catalog.sshKeys}
                        selected={data.hetzner_ssh_key_ids}
                        onChange={(selected) => setData('hetzner_ssh_key_ids', selected)}
                        searchPlaceholder="Search SSH keys…"
                        emptyText="No account keys found"
                    />
                    <div className="grid gap-4 lg:grid-cols-2">
                        <MultiPicker
                            id="hetzner-firewalls"
                            label="Firewalls"
                            options={catalog.firewalls}
                            selected={data.hetzner_firewall_ids}
                            onChange={(selected) => setData('hetzner_firewall_ids', selected)}
                            searchPlaceholder="Search firewalls…"
                            emptyText="No firewalls found"
                        />
                        <MultiPicker
                            id="hetzner-networks"
                            label="Private networks"
                            options={networks.map((network) => ({
                                value: String(network.id),
                                label: network.name,
                                description: network.ipRange,
                            }))}
                            selected={data.hetzner_network_ids}
                            onChange={(selected) => setData('hetzner_network_ids', selected)}
                            searchPlaceholder="Search networks…"
                            emptyText="No compatible networks"
                        />
                    </div>
                    <div className="grid justify-items-start gap-3 lg:grid-cols-3">
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={data.enable_ipv4}
                                onCheckedChange={(checked) => setData('enable_ipv4', checked === true)}
                            />
                            Enable IPv4
                        </label>
                        <label className="flex items-center gap-2 text-[13px]">
                            <Checkbox
                                checked={data.enable_ipv6}
                                onCheckedChange={(checked) => setData('enable_ipv6', checked === true)}
                            />
                            Enable IPv6
                        </label>
                        <div className="flex flex-col gap-1">
                            <label className="flex items-center gap-2 text-[13px]">
                                <Checkbox
                                    checked={data.enable_backups}
                                    onCheckedChange={(checked) => setData('enable_backups', checked === true)}
                                />
                                Enable Hetzner backups
                            </label>
                            <p className="text-muted-foreground text-[11px]">
                                Adds 20% to the provider server price
                                {selectedType?.backupPrice ? ` (${selectedType.backupPrice}/mo)` : ''}.
                            </p>
                        </div>
                    </div>
                    <FieldError message={errors.enable_ipv4} />
                    <div className="border-t pt-4">
                        <CloudInitSection
                            open={cloudInitOpen || data.cloud_init_script !== '' || data.cloud_init_script_id !== null}
                            onOpen={() => setCloudInitOpen(true)}
                            scripts={scripts}
                            values={data}
                            errors={cloudInitErrors}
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
