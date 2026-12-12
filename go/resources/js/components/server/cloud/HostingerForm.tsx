import { useForm } from '@inertiajs/react';
import { useEffect, useState, type FormEvent } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';

import { CloudSelect } from './CloudSelect';
import { CheckField, FieldError, LimitReached, SummaryChips, TextField } from './CloudFormShared';
import { ImageScanningSection } from './ImageScanningSection';
import { MultiPicker } from './MultiPicker';
import { PrivateKeyPicker } from './PrivateKeyPicker';
import { orderUrl, type Choice, type CloudFormProps } from './types';

export interface HostingerCatalog {
    error: string;
    dataCenters: Choice[];
    osTemplates: { id: number; label: string }[];
    appTemplates: { id: number; label: string }[];
    prices: Choice[];
    publicKeys: Choice[];
    scripts: Choice[];
    defaultTemplateId: number | null;
}

const reloadOnly = ['privateKeys', 'selectedKeyId'];

const templateOptions = (templates: { id: number; label: string }[]) =>
    templates.map((template) => ({ value: String(template.id), label: template.label }));

export function HostingerForm({
    catalog,
    provider,
    token,
    limitReached,
    privateKeys,
    selectedKeyId,
    canCreateKey,
    defaultName,
    scanImages,
    fromOnboarding,
}: CloudFormProps & { catalog: HostingerCatalog }) {
    const [pickedKey, setPickedKey] = useState<number | null>(null);
    const form = useForm({
        server_name: defaultName,
        data_center_id: '',
        price_id: '',
        os_template_id: catalog.defaultTemplateId === null ? '' : String(catalog.defaultTemplateId),
        app_template_id: '',
        private_key_id: selectedKeyId,
        enable_backups: false,
        hostinger_public_key_ids: [] as number[],
        post_install_script_id: '',
        scan_images: scanImages ? 'on' : 'off',
    });
    const { data, setData, errors } = form;

    useEffect(() => {
        if (pickedKey === null) {
            setData('private_key_id', selectedKeyId);
        }
    }, [pickedKey, selectedKeyId]);

    const summary = [
        data.enable_backups && 'Weekly backups',
        data.hostinger_public_key_ids.length > 0 &&
            `${data.hostinger_public_key_ids.length} extra SSH ${data.hostinger_public_key_ids.length === 1 ? 'key' : 'keys'}`,
        data.post_install_script_id !== '' && 'Post-install script',
    ].filter((item): item is string => typeof item === 'string');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.transform((current) => {
            const { os_template_id, app_template_id, post_install_script_id, data_center_id, ...rest } = current;
            const template = app_template_id !== '' ? app_template_id : os_template_id;

            return {
                ...rest,
                data_center_id: data_center_id === '' ? null : Number(data_center_id),
                template_id: template === '' ? null : Number(template),
                post_install_script_id: post_install_script_id === '' ? null : Number(post_install_script_id),
            };
        });
        form.post(orderUrl(provider, token, fromOnboarding), {
            preserveScroll: true,
        });
    };

    // The server names some fields after the PHP properties, so they are not keys of the form data.
    const fieldErrors: Record<string, string | undefined> = errors;
    const templateError = fieldErrors.template_id;

    return (
        <form onSubmit={submit} className="flex flex-col gap-6">
            <SettingsSection
                title="Hostinger server"
                description="Choose the data center, plan, operating system, and Coolify SSH key."
                actions={
                    <Button type="submit" disabled={form.processing || limitReached || data.private_key_id === 0}>
                        Buy and create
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
                                helper="A friendly name shown in Coolify and used as the VPS hostname."
                                error={errors.server_name}
                            />
                        </div>
                        <CloudSelect
                            id="hostinger-data-center"
                            label="Data center"
                            value={data.data_center_id}
                            placeholder="Select a data center"
                            options={catalog.dataCenters}
                            onChange={(value) => setData('data_center_id', value)}
                            error={errors.data_center_id}
                        />
                        <CloudSelect
                            id="hostinger-price"
                            label="Plan and billing period"
                            value={data.price_id}
                            placeholder="Select a plan"
                            disabled={data.data_center_id === ''}
                            options={catalog.prices}
                            onChange={(value) => setData('price_id', value)}
                            error={errors.price_id}
                        />
                        <CloudSelect
                            id="hostinger-os"
                            label="Operating system"
                            value={data.os_template_id}
                            placeholder="Select an operating system"
                            disabled={data.price_id === ''}
                            options={templateOptions(catalog.osTemplates)}
                            onChange={(value) =>
                                setData((current) => ({ ...current, os_template_id: value, app_template_id: '' }))
                            }
                            error={data.app_template_id === '' ? templateError : undefined}
                        />
                        <CloudSelect
                            id="hostinger-app"
                            label="Operating system with application"
                            value={data.app_template_id}
                            placeholder="Or select an operating system with an application"
                            disabled={data.price_id === ''}
                            optional
                            options={templateOptions(catalog.appTemplates)}
                            onChange={(value) =>
                                setData((current) => ({ ...current, app_template_id: value, os_template_id: '' }))
                            }
                            helper="Replaces the operating system selected above. Applications and panels, such as another Coolify or CyberPanel, can conflict with the Coolify proxy on ports 80 and 443."
                            error={data.app_template_id === '' ? undefined : templateError}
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
                                This key is added to the Hostinger VPS automatically.
                            </p>
                        </div>
                    </div>
                </div>
            </SettingsSection>

            <SettingsSection
                title="Advanced options"
                description="Provider backups, account SSH keys, and post-install automation."
            >
                <SummaryChips items={summary} />
                <div className="flex flex-col gap-4">
                    <div className="grid items-start justify-items-start gap-3 lg:grid-cols-2">
                        <CheckField
                            label="Enable weekly Hostinger backups (extra cost)"
                            checked={data.enable_backups}
                            onChange={(checked) => setData('enable_backups', checked)}
                            helper="Hostinger charges extra for backups. Check the price in hPanel before you enable them."
                        />
                    </div>
                    <MultiPicker
                        id="hostinger-public-keys"
                        label="Extra SSH keys"
                        helper="Existing keys from the Hostinger account."
                        options={catalog.publicKeys}
                        selected={data.hostinger_public_key_ids}
                        onChange={(selected) => setData('hostinger_public_key_ids', selected)}
                        parse={Number}
                        searchPlaceholder="Search SSH keys…"
                        emptyText="No account keys found"
                    />
                    <FieldError message={fieldErrors.hostinger_public_key_ids} />
                    {catalog.scripts.length > 0 ? (
                        <CloudSelect
                            id="hostinger-script"
                            label="Hostinger post-install script"
                            value={data.post_install_script_id}
                            placeholder="No post-install script"
                            optional
                            options={[{ value: '', label: 'No post-install script' }, ...catalog.scripts]}
                            onChange={(value) => setData('post_install_script_id', value)}
                            helper="Hostinger runs this as /post_install after setup and writes output to /post_install.log."
                            error={fieldErrors.post_install_script_id}
                        />
                    ) : null}
                    <div
                        role="note"
                        className="bg-warning/10 border-warning/30 flex flex-col gap-1 rounded-lg border px-3 py-2"
                    >
                        <p className="text-warning text-[12px] font-medium">This purchase is billed by Hostinger</p>
                        <p className="text-[12px]">
                            The VPS is purchased with your Hostinger account&apos;s default payment method. Review the
                            selected plan and billing period before continuing.
                        </p>
                    </div>
                </div>
            </SettingsSection>

            <ImageScanningSection value={data.scan_images} onChange={(value) => setData('scan_images', value)} />
        </form>
    );
}
