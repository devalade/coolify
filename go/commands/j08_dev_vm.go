package commands

// J-08: the development VM commands. Their actions (libvirt, Lima, cloud-init)
// belong to X-06, so the commands keep the PHP guards and the profile rules and
// call a seam that reports the missing action instead of pretending a VM
// started.

import (
	"context"
	"flag"
	"fmt"
	"strconv"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/model"

	"app/models"
)

// j08TraefikExampleResolver is SeedDevelopmentTraefikCertificates::RESOLVER.
const j08TraefikExampleResolver = "coolify-dev-examples"

// j08StartDevelopmentQemuVMs is ManageDevelopmentQemuVm::run().
var j08StartDevelopmentQemuVMs = func(_ context.Context, _ *console.Console, profiles []string, asLocalhost, fresh, gpu bool) error {
	return fmt.Errorf("the development QEMU actions are not ported yet (X-06); cannot start %v (localhost %t, fresh %t, gpu %t)", profiles, asLocalhost, fresh, gpu)
}

// j08SeedDevelopmentQemuServer is SeedDevelopmentQemuServer::run(). It returns
// the server row that the action seeded.
var j08SeedDevelopmentQemuServer = func(_ context.Context, profile string, dropOthers, asLocalhost bool, ip string, port int) (*models.Server, error) {
	return nil, fmt.Errorf("the development QEMU seed action is not ported yet (X-06); cannot seed %s", profile)
}

// j08StartDevelopmentInstanceDatabase is StartDevelopmentInstanceDatabase::run().
var j08StartDevelopmentInstanceDatabase = func(_ context.Context, _ *models.Server) error {
	return fmt.Errorf("the development instance database action is not ported yet (X-06)")
}

// j08InstallDevelopmentGpuDriver is InstallDevelopmentGpuDriver::run().
var j08InstallDevelopmentGpuDriver = func(_ context.Context, _ *models.Server) error {
	return fmt.Errorf("the development GPU driver action is not ported yet (X-06)")
}

// j08SeedDevelopmentTraefikCertificates is
// SeedDevelopmentTraefikCertificates::run().
var j08SeedDevelopmentTraefikCertificates = func(_ context.Context, _ *models.Server) (int, error) {
	return 0, fmt.Errorf("the development Traefik certificate action is not ported yet (X-06)")
}

// ManageDevelopmentQemuVM starts and seeds the development QEMU VMs.
type ManageDevelopmentQemuVM struct {
	AsLocalhost bool
	Fresh       bool
	GPU         bool
}

func (*ManageDevelopmentQemuVM) Name() string { return "dev:qemu" }

func (*ManageDevelopmentQemuVM) Description() string {
	return "Start (or create) selected development QEMU VMs and seed their Coolify servers"
}

func (c *ManageDevelopmentQemuVM) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "PROFILES", Description: "Profile keys from config/development-qemu", Many: true},
	}
}

func (c *ManageDevelopmentQemuVM) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.AsLocalhost, "as-localhost", false, "Use the VM for the localhost server (id 0)")
	flags.BoolVar(&c.Fresh, "fresh", false, "Destroy and recreate the selected VMs instead of reusing them")
	flags.BoolVar(&c.GPU, "gpu", false, "Pass the NVIDIA GPU of the host through to the VM and install its driver")
}

func (c *ManageDevelopmentQemuVM) Run(ctx context.Context, con *console.Console) error {
	if !j08IsDev(ctx) {
		con.Error("This command may only run in development mode.")

		return console.Exit(1)
	}

	profiles := con.Args
	if len(profiles) == 0 {
		con.Error("Name at least one QEMU profile to start.")

		return console.Exit(1)
	}

	if c.AsLocalhost && len(profiles) != 1 {
		con.Error("Select exactly one QEMU profile for localhost.")

		return console.Exit(1)
	}

	if c.GPU {
		if len(profiles) != 1 || profiles[0] != "ubuntu-root" {
			con.Error("GPU passthrough needs exactly one Ubuntu root profile (ubuntu-root).")

			return console.Exit(1)
		}
	}

	if err := j08StartDevelopmentQemuVMs(ctx, con, profiles, c.AsLocalhost, c.Fresh, c.GPU); err != nil {
		return err
	}

	for _, profile := range profiles {
		con.Infof("Started and seeded %s.", profile)
	}

	return nil
}

// SeedDevelopmentQemuServer seeds one development QEMU server in the database.
type SeedDevelopmentQemuServer struct {
	KeepOthers  bool
	AsLocalhost bool
	IP          string
	Port        int
	GPU         bool
}

func (*SeedDevelopmentQemuServer) Name() string { return "dev:qemu:seed" }

func (*SeedDevelopmentQemuServer) Description() string {
	return "Seed one development QEMU server in the Coolify database"
}

func (c *SeedDevelopmentQemuServer) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "PROFILE", Description: "Profile key from config/development-qemu", Required: true},
	}
}

func (c *SeedDevelopmentQemuServer) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.KeepOthers, "keep-others", false, "Keep the servers of the other profiles")
	flags.BoolVar(&c.AsLocalhost, "as-localhost", false, "Use the VM for the localhost server (id 0)")
	flags.StringVar(&c.IP, "ip", "", "SSH `host` instead of the profile IP")
	flags.IntVar(&c.Port, "port", 22, "SSH `port`")
	flags.BoolVar(&c.GPU, "gpu", false, "Install the NVIDIA driver and container toolkit in the VM")
}

func (c *SeedDevelopmentQemuServer) Run(ctx context.Context, con *console.Console) error {
	if !j08IsDev(ctx) {
		con.Error("This command may only run in development mode.")

		return console.Exit(1)
	}

	profile := ""
	if len(con.Args) > 0 {
		profile = con.Args[0]
	}

	server, err := j08SeedDevelopmentQemuServer(ctx, profile, !c.KeepOthers, c.AsLocalhost, c.IP, c.Port)
	if err != nil {
		return err
	}

	con.Infof("Seeded %s at %s.", server.Name, server.IP)

	if c.AsLocalhost {
		if err := j08StartDevelopmentInstanceDatabase(ctx, server); err != nil {
			con.Warnf("Could not start the coolify-db container for instance backups: %v", err)
		} else {
			con.Info("Started the coolify-db container for instance backups.")
		}
	}

	if c.GPU {
		con.Info("Installing the NVIDIA driver and container toolkit. This can take some minutes.")
		if err := j08InstallDevelopmentGpuDriver(ctx, server); err != nil {
			return err
		}
		con.Info("The GPU is ready.")
	}

	return nil
}

// SeedDevelopmentTraefikCertificates adds example certificates to a
// development server's Traefik acme.json.
type SeedDevelopmentTraefikCertificates struct {
	Server string
}

func (*SeedDevelopmentTraefikCertificates) Name() string { return "dev:traefik-certificates" }

func (*SeedDevelopmentTraefikCertificates) Description() string {
	return "Add example TLS certificates to the Traefik acme.json of a development server"
}

func (c *SeedDevelopmentTraefikCertificates) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "SERVER", Description: "Server id"},
	}
}

func (c *SeedDevelopmentTraefikCertificates) Run(ctx context.Context, con *console.Console) error {
	if !j08IsDev(ctx) {
		con.Error("This command may only run in development mode.")

		return console.Exit(1)
	}

	id := int64(0)
	if len(con.Args) > 0 && con.Args[0] != "" {
		parsed, err := strconv.ParseInt(con.Args[0], 10, 64)
		if err != nil {
			return fmt.Errorf("the server argument must be a server ID, got %q", con.Args[0])
		}
		id = parsed
	}

	server, err := model.Find[models.Server](ctx, id)
	if err != nil {
		return fmt.Errorf("load server %d: %w", id, err)
	}

	count, err := j08SeedDevelopmentTraefikCertificates(ctx, &server)
	if err != nil {
		return err
	}

	con.Infof("Added %d example certificates to %s under the %s resolver.", count, server.Name, j08TraefikExampleResolver)

	return nil
}

// j08IsDev is isDev().
func j08IsDev(ctx context.Context) bool {
	return laravelconfig.From(ctx).App.Env == laravelconfig.Local
}
