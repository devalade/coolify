package serveractions_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"app/internal/serveractions"
)

// e17Commands is the output of testdata/record_commands.php, generated from the
// PHP command builders.
type e17Commands struct {
	UpdateAll     map[string][]string            `json:"update_all"`
	UpdatePackage map[string][]string            `json:"update_package"`
	RemoveUnused  map[string][]string            `json:"remove_unused"`
	Security      map[string]map[string][]string `json:"security_updates"`
	Configured    map[string]string              `json:"configured_check"`
	Support       map[string]bool                `json:"support"`
	AptConfig     string                         `json:"apt_config"`
	TimerDropIn   string                         `json:"timer_drop_in"`
	ServiceDropIn string                         `json:"service_drop_in"`
	TimeValid     bool                           `json:"timer_pattern_valid"`
	TimeInvalid   bool                           `json:"timer_pattern_invalid"`
}

func e17LoadCommands(t *testing.T) e17Commands {
	t.Helper()

	raw, err := os.ReadFile("testdata/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	var commands e17Commands
	if err := json.Unmarshal(raw, &commands); err != nil {
		t.Fatal(err)
	}

	return commands
}

// TestPackageCommandsMatchPHP compares the update and removal commands with
// the output of UpdatePackage and RemoveUnusedPackages.
func TestPackageCommandsMatchPHP(t *testing.T) {
	commands := e17LoadCommands(t)

	for manager, want := range commands.UpdateAll {
		if got := serveractions.UpdatePackageCommands(manager, nil); !reflect.DeepEqual(got, want) {
			t.Errorf("%s all: want %v, got %v", manager, want, got)
		}
	}

	escaped := "'foo' 'bar'"
	for manager, want := range commands.UpdatePackage {
		if got := serveractions.UpdatePackageCommands(manager, &escaped); !reflect.DeepEqual(got, want) {
			t.Errorf("%s packages: want %v, got %v", manager, want, got)
		}
	}

	for manager, want := range commands.RemoveUnused {
		if got := serveractions.RemoveUnusedPackagesCommands(manager); !reflect.DeepEqual(got, want) {
			t.Errorf("%s remove: want %v, got %v", manager, want, got)
		}
	}

	updated, err := serveractions.UpdatePackages("apt", []string{"foo", "bar"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated, commands.UpdatePackage["apt"]) {
		t.Errorf("validated package update: want %v, got %v", commands.UpdatePackage["apt"], updated)
	}

	if _, err := serveractions.UpdatePackages("apt", nil, false); err != serveractions.ErrPackageNameRequired {
		t.Errorf("empty packages: %v", err)
	}
	if _, err := serveractions.UpdatePackages("apt", []string{"--force"}, false); err != serveractions.ErrInvalidPackageName {
		t.Errorf("invalid package: %v", err)
	}
	if _, err := serveractions.UpdatePackages("pacman", []string{"foo"}, false); err != serveractions.ErrFullUpgradeOnly {
		t.Errorf("pacman package: %v", err)
	}
	if _, err := serveractions.UpdatePackages("gentoo", nil, true); err != serveractions.ErrOSNotSupported {
		t.Errorf("unknown manager: %v", err)
	}
	if serveractions.SupportsUnusedPackageRemoval("apk") {
		t.Error("apk supports unused package removal")
	}
}

// TestSecurityUpdateCommandsMatchPHP compares the security update commands
// with the output of ConfigureAutomaticSecurityUpdates.
func TestSecurityUpdateCommandsMatchPHP(t *testing.T) {
	commands := e17LoadCommands(t)

	for manager, variants := range commands.Security {
		for action, want := range variants {
			enabled := action == "enable"
			got, err := serveractions.SecurityUpdateCommands(manager, enabled, "03:30")
			if err != nil {
				t.Fatalf("%s %s: %v", manager, action, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s: want %v, got %v", manager, action, want, got)
			}
		}
	}

	for manager, want := range commands.Configured {
		got, err := serveractions.ConfiguredCheckCommand(manager, "03:30")
		if err != nil {
			t.Fatalf("%s check: %v", manager, err)
		}
		if got != want {
			t.Errorf("%s check:\nwant %q\ngot  %q", manager, want, got)
		}
	}

	for manager, want := range commands.Support {
		if got := serveractions.SupportsSecurityUpdates(manager); got != want {
			t.Errorf("support %s: want %v, got %v", manager, want, got)
		}
	}
	if serveractions.SupportsSecurityUpdates("zypper") {
		t.Error("zypper supports security updates")
	}

	if got := serveractions.AptConfig(); got != commands.AptConfig {
		t.Errorf("apt config:\nwant %q\ngot  %q", commands.AptConfig, got)
	}
	if got := serveractions.TimerDropIn("03:30"); got != commands.TimerDropIn {
		t.Errorf("timer drop-in: want %q, got %q", commands.TimerDropIn, got)
	}
	if got := serveractions.ServiceDropIn(); got != commands.ServiceDropIn {
		t.Errorf("service drop-in: want %q, got %q", commands.ServiceDropIn, got)
	}

	if got := serveractions.SecurityUpdateTimePattern.MatchString("03:30"); got != commands.TimeValid {
		t.Errorf("03:30: want %v, got %v", commands.TimeValid, got)
	}
	if got := serveractions.SecurityUpdateTimePattern.MatchString("3:30"); got != commands.TimeInvalid {
		t.Errorf("3:30: want %v, got %v", commands.TimeInvalid, got)
	}
	if _, err := serveractions.SecurityUpdateCommands("apt", true, "3:30"); err != nil {
		t.Errorf("an invalid time is not refused by the command builder: %v", err)
	}
	if _, err := serveractions.SecurityUpdateCommands("apk", true, "03:30"); err != serveractions.ErrSecurityUpdatesUnsupported {
		t.Errorf("apk: %v", err)
	}
}
