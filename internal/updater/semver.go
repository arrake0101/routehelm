package updater

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// DefaultAppVersion is overridable at link time via:
// -ldflags "-X routehelm/internal/updater.DefaultAppVersion=<version>"
var DefaultAppVersion = "1.1.0"

// CurrentAppVersion reads ROUTEHELM_APP_VERSION dynamically, defaulting to 1.1.0.
func CurrentAppVersion() string {
	if v := strings.TrimSpace(os.Getenv("ROUTEHELM_APP_VERSION")); v != "" {
		return v
	}
	return DefaultAppVersion
}

type Semver struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
}

func isSemverIdentPart(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-') {
			return false
		}
	}
	return true
}

func ParseSemver(raw string) (Semver, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Semver{}, fmt.Errorf("%w: empty version", ErrInvalidManifest)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == '/' || c == '\\' {
			return Semver{}, fmt.Errorf("%w: invalid character in version %q", ErrInvalidManifest, raw)
		}
	}
	if strings.Contains(s, "..") {
		return Semver{}, fmt.Errorf("%w: invalid '..' in version %q", ErrInvalidManifest, raw)
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		buildStr := s[idx+1:]
		s = s[:idx]
		if buildStr == "" {
			return Semver{}, fmt.Errorf("%w: empty build metadata in %q", ErrInvalidManifest, raw)
		}
		for _, part := range strings.Split(buildStr, ".") {
			if !isSemverIdentPart(part) {
				return Semver{}, fmt.Errorf("%w: invalid build identifier %q in %q", ErrInvalidManifest, part, raw)
			}
		}
	}
	if s == "" {
		return Semver{}, fmt.Errorf("%w: empty version", ErrInvalidManifest)
	}
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		preStr := s[idx+1:]
		s = s[:idx]
		if preStr == "" {
			return Semver{}, fmt.Errorf("%w: empty prerelease in %q", ErrInvalidManifest, raw)
		}
		pre = strings.Split(preStr, ".")
		for _, part := range pre {
			if !isSemverIdentPart(part) {
				return Semver{}, fmt.Errorf("%w: invalid prerelease identifier %q in %q", ErrInvalidManifest, part, raw)
			}
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Semver{}, fmt.Errorf("%w: invalid semver %q", ErrInvalidManifest, raw)
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return Semver{}, fmt.Errorf("%w: invalid numeric semver %q", ErrInvalidManifest, raw)
	}
	return Semver{
		Major:      maj,
		Minor:      min,
		Patch:      pat,
		Prerelease: pre,
	}, nil
}

// CompareSemver returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareSemver(aRaw, bRaw string) (int, error) {
	a, err := ParseSemver(aRaw)
	if err != nil {
		return 0, err
	}
	b, err := ParseSemver(bRaw)
	if err != nil {
		return 0, err
	}
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major), nil
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor), nil
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch), nil
	}
	// Release > prerelease
	if len(a.Prerelease) == 0 && len(b.Prerelease) == 0 {
		return 0, nil
	}
	if len(a.Prerelease) == 0 {
		return 1, nil
	}
	if len(b.Prerelease) == 0 {
		return -1, nil
	}
	n := len(a.Prerelease)
	if len(b.Prerelease) < n {
		n = len(b.Prerelease)
	}
	for i := 0; i < n; i++ {
		ap, bp := a.Prerelease[i], b.Prerelease[i]
		if ap == bp {
			continue
		}
		ai, aErr := strconv.Atoi(ap)
		bi, bErr := strconv.Atoi(bp)
		switch {
		case aErr == nil && bErr == nil:
			return cmpInt(ai, bi), nil
		case aErr == nil && bErr != nil:
			return -1, nil
		case aErr != nil && bErr == nil:
			return 1, nil
		default:
			if ap < bp {
				return -1, nil
			}
			return 1, nil
		}
	}
	return cmpInt(len(a.Prerelease), len(b.Prerelease)), nil
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
