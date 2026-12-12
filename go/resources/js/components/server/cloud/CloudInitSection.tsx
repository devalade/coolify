import { Plus } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import { CloudSelect } from './CloudSelect';
import type { SavedScript } from './types';

export interface CloudInitValues {
    cloud_init_script: string;
    cloud_init_script_id: number | null;
    save_cloud_init_script: boolean;
    cloud_init_script_name: string;
}

interface CloudInitSectionProps {
    open: boolean;
    onOpen: () => void;
    scripts: SavedScript[];
    values: CloudInitValues;
    errors: Partial<Record<keyof CloudInitValues, string>>;
    onChange: (values: Partial<CloudInitValues>) => void;
    onClear: () => void;
}

const textareaClass =
    'border-input dark:bg-input/30 flex min-h-40 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

/** The optional cloud-init script of the order forms. */
export function CloudInitSection({ open, onOpen, scripts, values, errors, onChange, onClear }: CloudInitSectionProps) {
    if (!open) {
        return (
            <Button type="button" variant="outline" onClick={onOpen}>
                <Plus aria-hidden="true" className="size-3.5" />
                Add cloud-init script
            </Button>
        );
    }

    const options = [
        { value: '', label: 'Start with an empty script' },
        ...scripts.map((script) => ({
            value: String(script.id),
            label: script.name,
        })),
    ];

    return (
        <div className="flex flex-col gap-4">
            <div className="grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_auto]">
                <CloudSelect
                    id="cloud-init-saved"
                    label="Saved cloud-init script"
                    value={values.cloud_init_script_id === null ? '' : String(values.cloud_init_script_id)}
                    options={options}
                    placeholder="Start with an empty script"
                    optional
                    onChange={(value) => {
                        const script = scripts.find((item) => String(item.id) === value);
                        onChange(
                            script
                                ? {
                                      cloud_init_script_id: script.id,
                                      cloud_init_script: script.script,
                                      cloud_init_script_name: script.name,
                                  }
                                : { cloud_init_script_id: null },
                        );
                    }}
                />
                <Button type="button" variant="outline" onClick={onClear}>
                    Clear
                </Button>
            </div>
            <div className="flex flex-col gap-2">
                <Label htmlFor="cloud-init-script">Cloud-init script</Label>
                <textarea
                    id="cloud-init-script"
                    rows={8}
                    spellCheck={false}
                    value={values.cloud_init_script}
                    onChange={(event) => onChange({ cloud_init_script: event.target.value })}
                    placeholder="#cloud-config"
                    className={textareaClass}
                />
                {errors.cloud_init_script ? (
                    <p className="text-destructive text-xs">{errors.cloud_init_script}</p>
                ) : null}
            </div>
            <div className="grid items-end gap-4 sm:grid-cols-2">
                <label className="flex items-center gap-2 text-[13px]">
                    <Checkbox
                        checked={values.save_cloud_init_script}
                        onCheckedChange={(checked) =>
                            onChange({
                                save_cloud_init_script: checked === true,
                                ...(checked === true ? {} : { cloud_init_script_name: '' }),
                            })
                        }
                    />
                    Save this script for later
                </label>
                {values.save_cloud_init_script ? (
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="cloud-init-name">Saved script name</Label>
                        <Input
                            id="cloud-init-name"
                            value={values.cloud_init_script_name}
                            onChange={(event) =>
                                onChange({
                                    cloud_init_script_name: event.target.value,
                                })
                            }
                        />
                        {errors.cloud_init_script_name ? (
                            <p className="text-destructive text-xs">{errors.cloud_init_script_name}</p>
                        ) : null}
                    </div>
                ) : null}
            </div>
        </div>
    );
}
