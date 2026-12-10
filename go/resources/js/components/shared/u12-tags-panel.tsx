import { Form } from '@inertiajs/react';
import { X } from 'lucide-react';

import { U04Field, U04Section } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12TagsProps } from './u12-types';

/** The tags screen of a resource, ported from App\Livewire\Project\Shared\Tags. */
export default function U12TagsPanel({ base, tags }: { base: string; tags: U12TagsProps }) {
    return (
        <div className="flex flex-col gap-5">
            <U04Section
                title="Tags"
                description="Use tags to group resources and to redeploy them together by webhook."
            >
                {tags.assigned.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">No tags are assigned to this resource yet.</p>
                ) : (
                    <ul className="flex flex-wrap gap-2">
                        {tags.assigned.map((tag) => (
                            <li
                                key={tag.id}
                                className="bg-card flex items-center gap-1 rounded-full border py-0.5 pr-0.5 pl-2.5 text-[12px]"
                            >
                                <span>{tag.name}</span>
                                {tags.canUpdate ? (
                                    <Form action={`${base}/tags/detach`} method="post">
                                        {({ processing }) => (
                                            <>
                                                <input type="hidden" name="tag_id" value={tag.id} />
                                                <button
                                                    type="submit"
                                                    aria-label={`Remove tag ${tag.name}`}
                                                    disabled={processing}
                                                    className="text-muted-foreground hover:bg-accent hover:text-foreground flex size-5 items-center justify-center rounded-full"
                                                >
                                                    <X aria-hidden="true" className="size-3" />
                                                </button>
                                            </>
                                        )}
                                    </Form>
                                ) : null}
                            </li>
                        ))}
                    </ul>
                )}
            </U04Section>

            {tags.canUpdate ? (
                <U04Section title="Add tags" description="Separate several tags with a space. Tags are lowercase.">
                    <Form action={`${base}/tags`} method="post" resetOnSuccess className="flex flex-col gap-3">
                        {({ processing, errors }) => (
                            <>
                                <U04Field
                                    name="new_tags"
                                    label="New tags"
                                    placeholder="api production eu"
                                    error={errors.new_tags}
                                />
                                <div>
                                    <Button type="submit" disabled={processing}>
                                        Add tags
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>

                    {tags.available.length > 0 ? (
                        <div className="mt-4 flex flex-col gap-2 border-t pt-4">
                            <h3 className="text-[12px] font-semibold">Existing tags of your team</h3>
                            <ul className="flex flex-wrap gap-2">
                                {tags.available.map((tag) => (
                                    <li key={tag.id}>
                                        <Form action={`${base}/tags/attach`} method="post">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="tag_id" value={tag.id} />
                                                    <Button
                                                        type="submit"
                                                        size="sm"
                                                        variant="outline"
                                                        disabled={processing}
                                                    >
                                                        {tag.name}
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                    </li>
                                ))}
                            </ul>
                        </div>
                    ) : null}
                </U04Section>
            ) : null}
        </div>
    );
}
