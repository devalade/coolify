// Package imagescan ports Coolify's image scanning and SBOM engine:
// image references, scanner command lists, SBOM and vulnerability parsers,
// relevance rules, tag selection, and the SBOM exports.
package imagescan

import (
	"errors"
	"regexp"
	"strings"
)

// Image reference validation, mirroring App\Rules\DockerImageFormat and the
// patterns of App\Support\ValidationPatterns.
var (
	e21ImageNamePattern = regexp.MustCompile(`^(?:(?:(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(?::[0-9]+)?)/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*(?:@sha256)?$`)
	e21LiteralTag       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	e21Digest           = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	e21SHA256Tag        = regexp.MustCompile(`(?i):sha256?:`)
	e21DigestSuffix     = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})$`)
	e21TagAndDigest     = regexp.MustCompile(`^([^@]+):([^:/@]+)(@[^@]+)$`)
	e21ProxyRepository  = regexp.MustCompile(`^(?:[^/]+/)+dependency_proxy/containers/([^/]+(?:/[^/]+)*)$`)
	e21OfficialRepo     = regexp.MustCompile(`^library/[^/]+$`)
)

// ImageRef is a validated image reference split by the Docker reference
// grammar. The first path component is a registry only when it contains a dot
// or a colon, or is localhost; Docker Hub names get the library/ namespace.
type ImageRef struct {
	Registry   string
	Repository string
	Tag        *string
	Digest     *string
}

// ParseImageRef parses and validates a reference. Docker reads name:tag@digest
// by its digest alone, so the tag only has to be valid.
func ParseImageRef(ref string) (ImageRef, error) {
	if match := e21TagAndDigest.FindStringSubmatch(ref); match != nil {
		if !IsValidImageTag(match[2]) {
			return ImageRef{}, errors.New("Invalid image tag.")
		}
		ref = match[1] + match[3]
	}

	if ref == "" || !e21ValidImageNameAndTag(ref) {
		return ImageRef{}, errors.New("Invalid image reference.")
	}

	name := ref
	var tag, digest *string
	if at := strings.Index(ref, "@"); at >= 0 {
		digestValue := ref[at+1:]
		if !IsValidImageDigest(digestValue) {
			return ImageRef{}, errors.New("Invalid image digest.")
		}
		name = ref[:at]
		digest = &digestValue
	} else {
		lastColon := strings.LastIndex(ref, ":")
		lastSlash := strings.LastIndex(ref, "/")
		if lastColon >= 0 && (lastSlash < 0 || lastColon > lastSlash) {
			name = ref[:lastColon]
			tagValue := ref[lastColon+1:]
			if !IsValidImageTag(tagValue) {
				return ImageRef{}, errors.New("Invalid image tag.")
			}
			tag = &tagValue
		}
	}

	registry := "docker.io"
	repository := name
	if parts := strings.SplitN(name, "/", 2); len(parts) == 2 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		registry, repository = parts[0], parts[1]
	}
	if registry == "index.docker.io" {
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}

	return ImageRef{Registry: registry, Repository: repository, Tag: tag, Digest: digest}, nil
}

// e21ValidImageNameAndTag ports DockerImageFormat::validate with literal tags.
func e21ValidImageNameAndTag(ref string) bool {
	if e21SHA256Tag.MatchString(ref) {
		return false
	}

	imageName := ref
	var tag *string
	if match := e21DigestSuffix.FindStringSubmatch(ref); match != nil {
		imageName = match[1]
	} else {
		lastSlash := strings.LastIndex(ref, "/")
		from := 0
		if lastSlash >= 0 {
			from = lastSlash + 1
		}
		if colon := strings.Index(ref[from:], ":"); colon >= 0 {
			colon += from
			imageName = ref[:colon]
			tagValue := ref[colon+1:]
			tag = &tagValue
		}
	}

	return e21IsValidDockerImageName(imageName) && (tag == nil || *tag == "" || IsValidImageTag(*tag))
}

// e21IsValidDockerImageName ports ValidationPatterns::isValidDockerImageName.
func e21IsValidDockerImageName(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 255 {
		return false
	}

	return e21ImageNamePattern.MatchString(value)
}

// IsValidImageTag reports whether tag matches [A-Za-z0-9_][A-Za-z0-9._-]{0,127}.
func IsValidImageTag(tag string) bool {
	return e21LiteralTag.MatchString(tag)
}

// IsValidImageDigest reports whether digest matches sha256:<64 lowercase hex>.
func IsValidImageDigest(digest string) bool {
	return e21Digest.MatchString(digest)
}

// IsDockerOfficial reports whether the reference is a Docker Hub library image.
func (r ImageRef) IsDockerOfficial() bool {
	return r.Registry == "docker.io" && e21OfficialRepo.MatchString(r.Repository)
}

// WithTag returns the same repository with another tag and no digest.
func (r ImageRef) WithTag(tag string) (ImageRef, error) {
	if !IsValidImageTag(tag) {
		return ImageRef{}, errors.New("Invalid image tag.")
	}

	return ImageRef{Registry: r.Registry, Repository: r.Repository, Tag: &tag}, nil
}

// DockerHubUpstream maps a GitLab dependency proxy reference to the Docker Hub
// image behind it, keeping the tag. It returns false for every other reference.
func (r ImageRef) DockerHubUpstream() (ImageRef, bool) {
	if r.Registry == "docker.io" {
		return ImageRef{}, false
	}
	match := e21ProxyRepository.FindStringSubmatch(r.Repository)
	if match == nil {
		return ImageRef{}, false
	}
	repository := match[1]
	if !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}

	return ImageRef{Registry: "docker.io", Repository: repository, Tag: r.Tag}, true
}

// QualifiedName is the registry and repository without a tag or digest.
func (r ImageRef) QualifiedName() string {
	return r.Registry + "/" + r.Repository
}

// String is the short form Docker shows.
func (r ImageRef) String() string {
	var name string
	switch {
	case r.IsDockerOfficial():
		name = strings.TrimPrefix(r.Repository, "library/")
	case r.Registry == "docker.io":
		name = r.Repository
	default:
		name = r.QualifiedName()
	}

	switch {
	case r.Digest != nil:
		return name + "@" + *r.Digest
	case r.Tag != nil:
		return name + ":" + *r.Tag
	default:
		return name
	}
}
