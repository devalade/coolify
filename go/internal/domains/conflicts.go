package domains

import (
	"fmt"
	"strings"
)

// DomainEntry is one domain stored on a resource, with the compose service it
// belongs to when the resource is a compose stack.
type DomainEntry struct {
	Domain      string
	ServiceName string
}

// Resource is one domain owner a conflict check compares against. Callers
// resolve the models and set Hidden when the current user may not see it.
type Resource struct {
	UUID    string
	Name    string
	Type    string // "application" or "service"
	Link    string
	Hidden  bool
	Domains []DomainEntry
}

// Conflict is one domain that another resource already uses.
type Conflict struct {
	Domain       string
	ResourceName string
	ResourceLink *string
	ResourceUUID *string
	ResourceType string
	Message      string
	ServiceName  *string
}

// FindDomainConflicts reports the domains of the candidates that another
// resource in the same team already uses. skipUUID excludes the resource being
// edited, and a hidden resource never reveals its name.
func FindDomainConflicts(candidates []string, resources []Resource, instanceFQDN, skipUUID string) ([]Conflict, bool) {
	wanted := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		wanted[ConflictKey(stripTrailingSlash(candidate))] = true
	}

	var conflicts []Conflict
	for _, resource := range resources {
		if skipUUID != "" && resource.UUID == skipUUID {
			continue
		}

		for _, entry := range resource.Domains {
			domain := stripTrailingSlash(entry.Domain)
			if !wanted[ConflictKey(domain)] {
				continue
			}

			if resource.Hidden {
				conflicts = append(conflicts, Conflict{
					Domain:       domain,
					ResourceName: "another resource",
					ResourceType: resource.Type,
					Message:      fmt.Sprintf("Domain %s is already in use by another resource in this team", domain),
				})
				continue
			}

			conflict := Conflict{
				Domain:       domain,
				ResourceName: resource.Name,
				ResourceLink: &resource.Link,
				ResourceType: resource.Type,
			}
			if resource.UUID != "" {
				uuid := resource.UUID
				conflict.ResourceUUID = &uuid
			}
			if resource.Type == "service" {
				conflict.Message = fmt.Sprintf("Domain %s is already in use by service '%s'", domain, resource.Name)
			} else {
				conflict.Message = fmt.Sprintf("Domain %s is already in use by application '%s'", domain, resource.Name)
				if entry.ServiceName != "" {
					serviceName := entry.ServiceName
					conflict.ServiceName = &serviceName
					conflict.Message += fmt.Sprintf(" (service: %s)", serviceName)
				}
			}
			conflicts = append(conflicts, conflict)
		}
	}

	if instanceFQDN != "" {
		domain := stripTrailingSlash(instanceFQDN)
		if wanted[ConflictKey(domain)] {
			link := "#"
			conflicts = append(conflicts, Conflict{
				Domain:       domain,
				ResourceName: "Coolify Instance",
				ResourceLink: &link,
				ResourceType: "instance",
				Message:      fmt.Sprintf("Domain %s is already in use by this Coolify instance", domain),
			})
		}
	}

	return conflicts, len(conflicts) > 0
}

func stripTrailingSlash(domain string) string {
	if strings.HasSuffix(domain, "/") {
		return domain[:strings.LastIndex(domain, "/")]
	}

	return domain
}
