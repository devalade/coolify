package serverops

import "strings"

// supportedOS mirrors SUPPORTED_OS in bootstrap/helpers/constants.php. Each
// entry lists the /etc/os-release ID and ID_LIKE values of one family.
var supportedOS = []string{
	"ubuntu debian raspbian pop",
	"centos fedora rhel ol rocky amzn almalinux",
	"sles opensuse-leap opensuse-tumbleweed",
	"arch",
	"alpine",
}

// SupportedOSFromOSRelease matches the content of /etc/os-release against
// supportedOS: the ID first, then each ID_LIKE token (Manjaro has
// ID=manjaro and ID_LIKE=arch). Amazon Linux 2 is rejected because it reached
// its end of life and has yum instead of dnf. The returned group is the entry
// of supportedOS that matched.
func SupportedOSFromOSRelease(osRelease string) (string, bool) {
	values := map[string]string{}
	for _, line := range strings.Split(osRelease, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		value = strings.ToLower(value)
		value = strings.NewReplacer(`"`, "", `'`, "").Replace(value)
		values[key] = value
	}

	if values["ID"] == "amzn" && values["VERSION_ID"] == "2" {
		return "", false
	}

	candidates := []string{values["ID"]}
	candidates = append(candidates, strings.Split(values["ID_LIKE"], " ")...)

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		matches := 0
		group := ""
		for _, supported := range supportedOS {
			if strings.Contains(supported, candidate) {
				matches++
				group = supported
			}
		}
		if matches == 1 {
			return group, true
		}
	}

	return "", false
}

// OSFamily is the package manager family of a supported OS group.
type OSFamily string

const (
	OSDebian OSFamily = "debian"
	OSRhel   OSFamily = "rhel"
	OSSles   OSFamily = "sles"
	OSArch   OSFamily = "arch"
	OSAlpine OSFamily = "alpine"
)

// Family returns the install family of a group from SupportedOSFromOSRelease.
func Family(group string) (OSFamily, bool) {
	switch {
	case strings.Contains(group, "debian"):
		return OSDebian, true
	case strings.Contains(group, "rhel"):
		return OSRhel, true
	case strings.Contains(group, "sles"):
		return OSSles, true
	case strings.Contains(group, "arch"):
		return OSArch, true
	case strings.Contains(group, "alpine"):
		return OSAlpine, true
	default:
		return "", false
	}
}
