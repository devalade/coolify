package serverchecks

import (
	"sort"
	"time"
)

// LimitServer is one managed server for the plan limit check.
type LimitServer struct {
	ID            int64
	CreatedAt     time.Time
	ForceDisabled bool
}

// LimitPlan is what ServerLimitCheckJob changes: the newest servers over the
// limit are disabled, and a team below its limit enables a disabled server
// again.
type LimitPlan struct {
	Disable []int64
	Enable  []int64
}

// DecideServerLimit applies the team server limit.
func DecideServerLimit(servers []LimitServer, limit int) LimitPlan {
	plan := LimitPlan{}
	excess := len(servers) - limit
	if excess > 0 {
		sorted := make([]LimitServer, len(servers))
		copy(sorted, servers)
		sort.SliceStable(sorted, func(left, right int) bool {
			return sorted[left].CreatedAt.After(sorted[right].CreatedAt)
		})
		for _, server := range sorted[:excess] {
			plan.Disable = append(plan.Disable, server.ID)
		}

		return plan
	}
	for _, server := range servers {
		if server.ForceDisabled {
			plan.Enable = append(plan.Enable, server.ID)
		}
	}

	return plan
}

// TeamServerLimit is Team::limits: self-hosted and the root team are unlimited,
// cloud uses the custom limit or two servers.
func TeamServerLimit(selfHosted bool, teamID int64, customLimit *int32) int {
	if selfHosted || teamID == 0 {
		return 999999999999
	}
	if customLimit != nil {
		return int(*customLimit)
	}

	return 2
}
