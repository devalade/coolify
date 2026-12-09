import { Form } from '@inertiajs/react';

import { Button } from '@/components/ui/button';

interface Team {
    id: number;
    name: string;
}

interface SelectTeamProps {
    teams: Team[];
}

export default function SelectTeam({ teams }: SelectTeamProps) {
    return (
        <main className="bg-background flex min-h-screen items-center justify-center p-6">
            <section className="border-border bg-card w-full max-w-md rounded-lg border p-6 shadow-sm">
                <h1 className="text-xl font-semibold">Select a team</h1>
                <p className="text-muted-foreground mt-1 text-sm">Choose the team you want to work in.</p>

                <div className="mt-6 flex flex-col gap-2">
                    {teams.map((team) => (
                        <Form key={team.id} action="/select-team" method="post">
                            <input type="hidden" name="team_id" value={team.id} />
                            <Button type="submit" variant="outline" className="w-full justify-start">
                                {team.name}
                            </Button>
                        </Form>
                    ))}
                </div>
            </section>
        </main>
    );
}
