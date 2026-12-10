package resourceui

// U-12: the resource limits screen, ported from
// App\Livewire\Project\Shared\ResourceLimits. An application and every
// standalone database store the same seven columns.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

var (
	u12MemoryPattern = regexp.MustCompile(`^(0|\d+[bBkKmMgG])$`)
	u12CPUsPattern   = regexp.MustCompile(`^\d*\.?\d+$`)
	u12CPUSetPattern = regexp.MustCompile(`^\d+([,-]\d+)*$`)
)

type u12LimitsRow struct {
	CPUs        *string `db:"limits_cpus"`
	CPUSet      *string `db:"limits_cpuset"`
	CPUShares   *int32  `db:"limits_cpu_shares"`
	Memory      *string `db:"limits_memory"`
	MemorySwap  *string `db:"limits_memory_swap"`
	Swappiness  *int32  `db:"limits_memory_swappiness"`
	Reservation *string `db:"limits_memory_reservation"`
}

type u12LimitsProps struct {
	LimitsCPUs        string `json:"limitsCpus"`
	LimitsCPUSet      string `json:"limitsCpuset"`
	LimitsCPUShares   string `json:"limitsCpuShares"`
	LimitsMemory      string `json:"limitsMemory"`
	LimitsMemorySwap  string `json:"limitsMemorySwap"`
	LimitsSwappiness  string `json:"limitsMemorySwappiness"`
	LimitsReservation string `json:"limitsMemoryReservation"`
	CanUpdate         bool   `json:"canUpdate"`
}

func u12Text(value *string, fallback string) string {
	if value == nil {
		return fallback
	}

	return *value
}

func u12Number(value *int32, fallback int32) string {
	if value == nil {
		return strconv.Itoa(int(fallback))
	}

	return strconv.Itoa(int(*value))
}

// U12Limits answers GET of the resource limits screen.
func U12Limits(r *web.Request) *web.Response {
	return u12Show(r, u12ApplicationOrDatabase, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		row, err := db.Table(page.Resource.Table).WhereEq("id", page.Resource.ID).First[u12LimitsRow](r)
		if err != nil {
			return "", nil, web.Fail(fmt.Errorf("load the limits of %s %s: %w", page.Resource.Type, page.Resource.UUID, err))
		}
		canUpdate, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}

		return "Project/Shared/Resource/Limits", inertia.Props{"limits": u12LimitsProps{
			LimitsCPUs:        u12Text(row.CPUs, "0"),
			LimitsCPUSet:      u12Text(row.CPUSet, ""),
			LimitsCPUShares:   u12Number(row.CPUShares, 1024),
			LimitsMemory:      u12Text(row.Memory, "0"),
			LimitsMemorySwap:  u12Text(row.MemorySwap, "0"),
			LimitsSwappiness:  u12Number(row.Swappiness, 60),
			LimitsReservation: u12Text(row.Reservation, "0"),
			CanUpdate:         canUpdate,
		}}, nil
	})
}

// U12LimitsSave answers the limits form.
func U12LimitsSave(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12ApplicationOrDatabase)
	if failure != nil {
		return failure
	}
	var form struct {
		CPUs        string `json:"limits_cpus"`
		CPUSet      string `json:"limits_cpuset"`
		CPUShares   string `json:"limits_cpu_shares"`
		Memory      string `json:"limits_memory"`
		MemorySwap  string `json:"limits_memory_swap"`
		Swappiness  string `json:"limits_memory_swappiness"`
		Reservation string `json:"limits_memory_reservation"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	memory := u12Default(form.Memory, "0")
	swap := u12Default(form.MemorySwap, "0")
	reservation := u12Default(form.Reservation, "0")
	cpus := u12Default(form.CPUs, "0")
	cpuset := strings.TrimSpace(form.CPUSet)
	swappinessText := u12Default(form.Swappiness, "60")
	sharesText := u12Default(form.CPUShares, "1024")

	var invalid validation.Errors
	memoryMessage := "must be a number followed by a unit (b, k, m, g). Example: 256m, 1g. Use 0 for unlimited."
	if !u12MemoryPattern.MatchString(memory) {
		invalid.Add("limits_memory", "Maximum Memory Limit "+memoryMessage)
	}
	if !u12MemoryPattern.MatchString(swap) {
		invalid.Add("limits_memory_swap", "Maximum Swap Limit "+memoryMessage)
	}
	if !u12MemoryPattern.MatchString(reservation) {
		invalid.Add("limits_memory_reservation", "Soft Memory Limit "+memoryMessage)
	}
	if !u12CPUsPattern.MatchString(cpus) {
		invalid.Add("limits_cpus", "Number of CPUs must be a number (integer or decimal). Example: 0.5, 2.")
	}
	if cpuset != "" && !u12CPUSetPattern.MatchString(cpuset) {
		invalid.Add("limits_cpuset", "CPU sets must be a comma-separated list of CPU numbers or ranges. Example: 0-2 or 0,1,3.")
	}
	swappiness, err := strconv.Atoi(swappinessText)
	if err != nil {
		invalid.Add("limits_memory_swappiness", "Swappiness must be a whole number between 0 and 100.")
	} else if swappiness < 0 || swappiness > 100 {
		invalid.Add("limits_memory_swappiness", "Swappiness must be between 0 and 100.")
	}
	shares, err := strconv.Atoi(sharesText)
	if err != nil {
		invalid.Add("limits_cpu_shares", "CPU Weight must be a whole number.")
	} else if shares < 0 {
		invalid.Add("limits_cpu_shares", "CPU Weight must be a positive number.")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	var cpusetValue any
	if cpuset != "" {
		cpusetValue = cpuset
	}
	if _, err := db.Table(page.Resource.Table).WhereEq("id", page.Resource.ID).Update(r.Context(), db.Values{
		"limits_cpus":               cpus,
		"limits_cpuset":             cpusetValue,
		"limits_cpu_shares":         int32(shares),
		"limits_memory":             memory,
		"limits_memory_swap":        swap,
		"limits_memory_swappiness":  int32(swappiness),
		"limits_memory_reservation": reservation,
		"updated_at":                date.Now(r.Context()),
	}); err != nil {
		return web.Fail(fmt.Errorf("save the limits of %s %s: %w", page.Resource.Type, page.Resource.UUID, err))
	}
	u12Toast(r, "success", "Resource limits updated.")

	return u12Back(page, "resource-limits")
}

func u12Default(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}

	return value
}
