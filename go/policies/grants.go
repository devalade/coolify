package policies

import "slices"

// AccessGrants are the grants of one actor (a member or a token) in one team,
// with UUIDs resolved to IDs. A grant on a parent applies to its children:
// team, then project, then environment, then resource. The levels of all
// matching grants add up.
type AccessGrants struct {
	teamLevels            map[AccessLevel]bool
	projectLevels         map[int64]map[AccessLevel]bool
	environmentLevels     map[int64]map[AccessLevel]bool
	resourceLevels        map[string]map[AccessLevel]bool
	environmentProjects   map[int64]int64
	resourceEnvironments  map[string]int64
	projectEnvironmentIDs []int64
}

// UnrestrictedGrants gives every level on the whole team.
func UnrestrictedGrants() AccessGrants {
	return AccessGrants{teamLevels: expandLevels([]AccessLevel{LevelRoot})}
}

func expandLevels(levels []AccessLevel) map[AccessLevel]bool {
	expanded := map[AccessLevel]bool{}
	for _, level := range levels {
		for _, included := range level.Includes() {
			expanded[included] = true
		}
	}

	return expanded
}

// CoversWholeTeam reports whether a team-wide grant exists, so every project
// in the team is visible.
func (g AccessGrants) CoversWholeTeam() bool {
	return len(g.teamLevels) > 0
}

// Allows reports whether the grants give level on the project, environment, or
// resource. A nil argument skips that part of the chain.
func (g AccessGrants) Allows(level AccessLevel, projectID *int64, environmentID *int64, resourceUUID *string) bool {
	if g.teamLevels[level] {
		return true
	}
	if projectID != nil && g.projectLevels[*projectID][level] {
		return true
	}
	if environmentID != nil && g.environmentLevels[*environmentID][level] {
		return true
	}

	return resourceUUID != nil && g.resourceLevels[*resourceUUID][level]
}

// VisibleProjectIDs lists the projects the actor can open: granted projects
// and the parents of granted environments and resources.
func (g AccessGrants) VisibleProjectIDs() []int64 {
	ids := make([]int64, 0, len(g.projectLevels)+len(g.environmentProjects))
	for id := range g.projectLevels {
		ids = append(ids, id)
	}
	for _, id := range g.environmentProjects {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	return slices.Compact(ids)
}

// VisibleEnvironmentIDs lists the environments the actor can open, including
// the parents of granted resources.
func (g AccessGrants) VisibleEnvironmentIDs() []int64 {
	ids := g.FullEnvironmentIDs()
	for _, id := range g.resourceEnvironments {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	return slices.Compact(ids)
}

// FullEnvironmentIDs lists the environments where every resource is visible:
// granted directly or through the project.
func (g AccessGrants) FullEnvironmentIDs() []int64 {
	ids := make([]int64, 0, len(g.environmentLevels)+len(g.projectEnvironmentIDs))
	for id := range g.environmentLevels {
		ids = append(ids, id)
	}
	ids = append(ids, g.projectEnvironmentIDs...)

	slices.Sort(ids)

	return slices.Compact(ids)
}

// ResourceUUIDs lists the resources the actor was granted.
func (g AccessGrants) ResourceUUIDs() []string {
	uuids := make([]string, 0, len(g.resourceLevels))
	for uuid := range g.resourceLevels {
		uuids = append(uuids, uuid)
	}

	slices.Sort(uuids)

	return uuids
}
