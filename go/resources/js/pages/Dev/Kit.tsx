import { toast } from '@ui-sdk/react/toast';
import { CheckIcon, CodeIcon, HomeIcon, InboxIcon, MoonIcon, SettingsIcon, SunIcon } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import {
    Breadcrumb,
    BreadcrumbItem,
    BreadcrumbLink,
    BreadcrumbList,
    BreadcrumbPage,
    BreadcrumbSeparator,
} from '@/components/ui/breadcrumb';
import { Button, buttonVariants } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    DialogTrigger,
} from '@/components/ui/dialog';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Icon } from '@/components/ui/icon';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
    NavigationMenu,
    NavigationMenuContent,
    NavigationMenuItem,
    NavigationMenuLink,
    NavigationMenuList,
    NavigationMenuTrigger,
} from '@/components/ui/navigation-menu';
import { PlaceholderPattern } from '@/components/ui/placeholder-pattern';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Separator } from '@/components/ui/separator';
import {
    Sheet,
    SheetClose,
    SheetContent,
    SheetDescription,
    SheetFooter,
    SheetHeader,
    SheetTitle,
    SheetTrigger,
} from '@/components/ui/sheet';
import {
    Sidebar,
    SidebarContent,
    SidebarGroup,
    SidebarGroupContent,
    SidebarGroupLabel,
    SidebarHeader,
    SidebarMenu,
    SidebarMenuButton,
    SidebarMenuItem,
    SidebarProvider,
} from '@/components/ui/sidebar';
import { Skeleton } from '@/components/ui/skeleton';
import { Toaster } from '@/components/ui/sonner';
import { Spinner } from '@/components/ui/spinner';
import { Toggle } from '@/components/ui/toggle';
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';

type Theme = 'light' | 'dark';

function useKitTheme(): [Theme, () => void] {
    const [theme, setTheme] = useState<Theme>(() => {
        const stored = typeof window === 'undefined' ? null : window.localStorage.getItem('dev-kit-theme');

        return stored === 'light' ? 'light' : 'dark';
    });

    useEffect(() => {
        document.documentElement.classList.toggle('dark', theme === 'dark');
        document.documentElement.style.colorScheme = theme;
        window.localStorage.setItem('dev-kit-theme', theme);
    }, [theme]);

    return [theme, () => setTheme(theme === 'dark' ? 'light' : 'dark')];
}

export default function Kit() {
    const [theme, toggleTheme] = useKitTheme();

    return (
        <div className="min-h-screen bg-background px-6 py-8 text-foreground">
            <Toaster />

            <header className="mb-8 flex flex-wrap items-center justify-between gap-4">
                <div>
                    <h1 className="text-2xl font-semibold tracking-tight">UI kit</h1>
                    <p className="text-[13px] text-fg-faint">Every UI SDK component once, for visual review.</p>
                </div>
                <Button variant="outline" onClick={toggleTheme}>
                    <Icon iconNode={theme === 'dark' ? SunIcon : MoonIcon} />
                    {theme === 'dark' ? 'Light mode' : 'Dark mode'}
                </Button>
            </header>

            <div className="grid gap-6 xl:grid-cols-2">
                <Section title="Buttons" description="Variants, sizes, disabled, and a loading button.">
                    <div className="flex flex-wrap items-center gap-2">
                        <Button>Deploy</Button>
                        <Button variant="outline">Outline</Button>
                        <Button variant="secondary">Secondary</Button>
                        <Button variant="ghost">Ghost</Button>
                        <Button variant="link">Link</Button>
                        <Button variant="destructive">Delete</Button>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button size="sm">Small</Button>
                        <Button>Default</Button>
                        <Button size="lg">Large</Button>
                        <Button size="icon" aria-label="Settings">
                            <Icon iconNode={SettingsIcon} />
                        </Button>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button disabled>Disabled</Button>
                        <Button disabled>
                            <Spinner />
                            Deploying
                        </Button>
                    </div>
                </Section>

                <Section title="Badges" description="Solid, secondary, outline, and destructive pills.">
                    <div className="flex flex-wrap items-center gap-2">
                        <Badge>Running</Badge>
                        <Badge variant="secondary">Secondary</Badge>
                        <Badge variant="outline">Outline</Badge>
                        <Badge variant="destructive">Stopped</Badge>
                    </div>
                </Section>

                <Section title="Alerts" description="Default and destructive callouts.">
                    <Alert>
                        <AlertTitle>Heads up</AlertTitle>
                        <AlertDescription>A new Coolify version is available.</AlertDescription>
                    </Alert>
                    <Alert variant="destructive">
                        <AlertTitle>Deployment failed</AlertTitle>
                        <AlertDescription>The build step exited with code 1.</AlertDescription>
                    </Alert>
                </Section>

                <Section title="Form controls" description="Label, input, checkbox, and select.">
                    <div className="grid max-w-sm gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="kit-name">Application name</Label>
                            <Input id="kit-name" placeholder="adonisjs" />
                        </div>
                        <div className="flex items-center gap-2">
                            <Checkbox id="kit-cache" defaultChecked />
                            <Label htmlFor="kit-cache">Use build cache</Label>
                        </div>
                        <div className="grid gap-1.5">
                            <Label>Build pack</Label>
                            <Select defaultValue="dockerfile">
                                <SelectTrigger className="w-full">
                                    <SelectValue placeholder="Select a build pack" />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="dockerfile">Dockerfile</SelectItem>
                                    <SelectItem value="railpack">Railpack</SelectItem>
                                    <SelectItem value="static">Static</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>
                    </div>
                </Section>

                <Section title="Toggles" description="Single toggle and a segmented group.">
                    <div className="flex flex-wrap items-center gap-3">
                        <Toggle aria-label="Toggle code">
                            <Icon iconNode={CodeIcon} />
                        </Toggle>
                        <ToggleGroup defaultValue={['server']} aria-label="Deployment target">
                            <ToggleGroupItem value="server">Server</ToggleGroupItem>
                            <ToggleGroupItem value="local">Local</ToggleGroupItem>
                            <ToggleGroupItem value="cloud">Cloud</ToggleGroupItem>
                        </ToggleGroup>
                    </div>
                </Section>

                <Section title="Card" description="Title row, content, and footer.">
                    <Card>
                        <CardHeader>
                            <CardTitle>postgresql-database</CardTitle>
                            <CardDescription>Running on production-server</CardDescription>
                        </CardHeader>
                        <CardContent className="text-sm text-fg-dim">
                            The database is healthy. Backups run every day at 03:00.
                        </CardContent>
                        <CardFooter className="gap-2">
                            <Button>Open</Button>
                            <Button variant="outline">Restart</Button>
                        </CardFooter>
                    </Card>
                </Section>

                <Section title="Breadcrumb" description="Nested trail of the current page.">
                    <Breadcrumb>
                        <BreadcrumbList>
                            <BreadcrumbItem>
                                <BreadcrumbLink href="#">Projects</BreadcrumbLink>
                            </BreadcrumbItem>
                            <BreadcrumbSeparator />
                            <BreadcrumbItem>
                                <BreadcrumbLink href="#">coolify</BreadcrumbLink>
                            </BreadcrumbItem>
                            <BreadcrumbSeparator />
                            <BreadcrumbItem>
                                <BreadcrumbPage>production</BreadcrumbPage>
                            </BreadcrumbItem>
                        </BreadcrumbList>
                    </Breadcrumb>
                </Section>

                <Section title="Avatar" description="Fallback initials in a round tile.">
                    <div className="flex items-center gap-3">
                        <Avatar>
                            <AvatarFallback>CY</AvatarFallback>
                        </Avatar>
                        <div className="text-[13px]">
                            <p className="font-medium">Alade C. Yessoufou</p>
                            <p className="text-fg-faint">Owner</p>
                        </div>
                    </div>
                </Section>

                <Section title="Separator and skeleton" description="Divider and loading placeholders.">
                    <div className="grid gap-3">
                        <Skeleton className="h-4 w-48" />
                        <Skeleton className="h-4 w-32" />
                        <Separator />
                        <div className="flex h-5 items-center gap-3 text-[13px]">
                            <span>Projects</span>
                            <Separator orientation="vertical" />
                            <span>Servers</span>
                        </div>
                    </div>
                </Section>

                <Section title="Spinner" description="Inline loading indicator.">
                    <div className="flex items-center gap-2 text-[13px] text-fg-dim">
                        <Spinner />
                        Loading deployments
                    </div>
                </Section>

                <Section title="Icon and placeholder" description="Lucide icon wrapper and a dotted placeholder.">
                    <div className="flex items-center gap-4">
                        <Icon iconNode={InboxIcon} className="size-5" />
                        <PlaceholderPattern className="h-20 w-40 rounded-lg border" />
                    </div>
                </Section>

                <Section title="Collapsible" description="Expandable section.">
                    <Collapsible>
                        <CollapsibleTrigger className={buttonVariants({ variant: 'outline' })}>
                            Advanced settings
                        </CollapsibleTrigger>
                        <CollapsibleContent className="pt-3 text-[13px] text-fg-dim">
                            The container restarts when the health check fails three times.
                        </CollapsibleContent>
                    </Collapsible>
                </Section>

                <Section title="Dialog" description="Modal with title, description, and footer.">
                    <Dialog>
                        <DialogTrigger className={buttonVariants({ variant: 'outline' })}>Open dialog</DialogTrigger>
                        <DialogContent>
                            <DialogHeader>
                                <DialogTitle>Delete the application?</DialogTitle>
                                <DialogDescription>
                                    The container and its volumes are removed. This cannot be undone.
                                </DialogDescription>
                            </DialogHeader>
                            <DialogFooter>
                                <DialogClose className={buttonVariants({ variant: 'outline' })}>Cancel</DialogClose>
                                <DialogClose className={buttonVariants({ variant: 'destructive' })}>Delete</DialogClose>
                            </DialogFooter>
                        </DialogContent>
                    </Dialog>
                </Section>

                <Section title="Dropdown menu" description="Menu with a label, items, and a separator.">
                    <DropdownMenu>
                        <DropdownMenuTrigger className={buttonVariants({ variant: 'outline' })}>Actions</DropdownMenuTrigger>
                        <DropdownMenuContent align="start">
                            <DropdownMenuLabel>Application</DropdownMenuLabel>
                            <DropdownMenuItem>Deploy</DropdownMenuItem>
                            <DropdownMenuItem>Restart</DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem variant="destructive">Stop</DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                </Section>

                <Section title="Sheet" description="Slide-over panel.">
                    <Sheet>
                        <SheetTrigger className={buttonVariants({ variant: 'outline' })}>Open sheet</SheetTrigger>
                        <SheetContent>
                            <SheetHeader>
                                <SheetTitle>Server details</SheetTitle>
                                <SheetDescription>production-server, reachable over SSH.</SheetDescription>
                            </SheetHeader>
                            <div className="px-4 text-[13px] text-fg-dim">Docker 28.0, 4 vCPU, 8 GB of memory.</div>
                            <SheetFooter>
                                <SheetClose className={buttonVariants({ variant: 'outline' })}>Close</SheetClose>
                            </SheetFooter>
                        </SheetContent>
                    </Sheet>
                </Section>

                <Section title="Tooltip" description="Hover label.">
                    <Tooltip>
                        <TooltipTrigger className={buttonVariants({ variant: 'outline' })}>Hover me</TooltipTrigger>
                        <TooltipContent>Redeploy without cache</TooltipContent>
                    </Tooltip>
                </Section>

                <Section title="Navigation menu" description="Horizontal menu with an opened panel.">
                    <NavigationMenu viewport={false}>
                        <NavigationMenuList>
                            <NavigationMenuItem>
                                <NavigationMenuLink href="#">Dashboard</NavigationMenuLink>
                            </NavigationMenuItem>
                            <NavigationMenuItem>
                                <NavigationMenuTrigger>Settings</NavigationMenuTrigger>
                                <NavigationMenuContent>
                                    <ul className="grid w-48 gap-1">
                                        <li>
                                            <NavigationMenuLink href="#">Team</NavigationMenuLink>
                                        </li>
                                        <li>
                                            <NavigationMenuLink href="#">Notifications</NavigationMenuLink>
                                        </li>
                                    </ul>
                                </NavigationMenuContent>
                            </NavigationMenuItem>
                        </NavigationMenuList>
                    </NavigationMenu>
                </Section>

                <Section title="Sidebar" description="Navigation rail, bounded to this card.">
                    <div className="h-56 overflow-hidden rounded-lg border">
                        <SidebarProvider defaultOpen>
                            <Sidebar collapsible="none" className="h-full">
                                <SidebarHeader className="text-[13px] font-semibold">Coolify</SidebarHeader>
                                <SidebarContent>
                                    <SidebarGroup>
                                        <SidebarGroupLabel>Project</SidebarGroupLabel>
                                        <SidebarGroupContent>
                                            <SidebarMenu>
                                                <SidebarMenuItem>
                                                    <SidebarMenuButton isActive>
                                                        <Icon iconNode={HomeIcon} />
                                                        <span>General</span>
                                                    </SidebarMenuButton>
                                                </SidebarMenuItem>
                                                <SidebarMenuItem>
                                                    <SidebarMenuButton>
                                                        <Icon iconNode={CheckIcon} />
                                                        <span>Health checks</span>
                                                    </SidebarMenuButton>
                                                </SidebarMenuItem>
                                            </SidebarMenu>
                                        </SidebarGroupContent>
                                    </SidebarGroup>
                                </SidebarContent>
                            </Sidebar>
                        </SidebarProvider>
                    </div>
                </Section>

                <Section title="Sonner" description="Toast region with every type.">
                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => toast.success('Application deployed')}>
                            Success
                        </Button>
                        <Button variant="outline" onClick={() => toast.info('Deployment queued')}>
                            Info
                        </Button>
                        <Button variant="outline" onClick={() => toast.warning('Domain not verified')}>
                            Warning
                        </Button>
                        <Button variant="outline" onClick={() => toast.error('Deployment failed')}>
                            Error
                        </Button>
                    </div>
                </Section>
            </div>
        </div>
    );
}

function Section({ title, description, children }: { title: string; description: string; children: ReactNode }) {
    return (
        <section className="flex flex-col gap-4 rounded-xl border border-border bg-card p-6">
            <div>
                <h2 className="text-sm font-semibold">{title}</h2>
                <p className="text-[11px] text-fg-faint">{description}</p>
            </div>
            {children}
        </section>
    );
}
