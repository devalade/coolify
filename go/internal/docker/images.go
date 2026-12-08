// Package docker holds the Docker command, output and image helpers of Coolify.
package docker

import (
	"regexp"
	"strings"
)

// Image is a parsed Docker image reference.
type Image struct {
	Registry string
	Name     string
	Tag      string
	Hash     bool
}

var p03ImageDigestPattern = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})$`)
var p03SHA256Pattern = regexp.MustCompile(`(?i)^[a-f0-9]{64}$`)

// ParseImage splits a reference such as registry:5000/team/app:1.2 or app@sha256:... .
func ParseImage(imageString string) Image {
	image := Image{Tag: "latest"}

	var mainPart string
	if match := p03ImageDigestPattern.FindStringSubmatch(imageString); match != nil {
		mainPart = match[1]
		image.Tag = match[2]
		image.Hash = true
	} else {
		searchFrom := 0
		if lastSlash := strings.LastIndex(imageString, "/"); lastSlash >= 0 {
			searchFrom = lastSlash + 1
		}
		if colon := strings.Index(imageString[searchFrom:], ":"); colon >= 0 {
			colon += searchFrom
			mainPart = imageString[:colon]
			image.Tag = imageString[colon+1:]
			image.Hash = p03SHA256Pattern.MatchString(image.Tag)
		} else {
			mainPart = imageString
		}
	}

	pathParts := strings.Split(mainPart, "/")
	if len(pathParts) > 1 && (strings.Contains(pathParts[0], ".") || strings.Contains(pathParts[0], ":")) {
		image.Registry = pathParts[0]
		image.Name = strings.Join(pathParts[1:], "/")
	} else {
		image.Name = mainPart
	}

	return image
}

// FullNameWithoutTag returns registry/name.
func (i Image) FullNameWithoutTag() string {
	if i.Registry != "" {
		return i.Registry + "/" + i.Name
	}

	return i.Name
}

// FullNameWithHash returns registry/name:tag, or registry/name@sha256:tag for a digest.
func (i Image) FullNameWithHash() string {
	if i.Hash {
		return i.FullNameWithoutTag() + "@sha256:" + i.Tag
	}

	return i.FullNameWithoutTag() + ":" + i.Tag
}

// String implements fmt.Stringer with the full image reference.
func (i Image) String() string {
	return i.FullNameWithHash()
}
