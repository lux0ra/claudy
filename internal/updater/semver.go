package updater

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// SemVer represents a parsed semantic version with support for post-release
// hotfix tags (e.g. 2.2.1-hotfix.1 > 2.2.1) as well as standard prereleases
// (e.g. 2.2.2-rc.1 < 2.2.2).
type SemVer struct {
	Raw        string
	Major      int
	Minor      int
	Patch      int
	Hotfix     int      // > 0 for -hotfix.N post-release hotfixes
	Prerelease []string // non-empty for -alpha.1, -beta.2, -rc.1, etc.
	Build      string
}

// ParseVersion parses a semantic version string with optional leading "v".
func ParseVersion(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SemVer{}, errors.New("empty version")
	}
	norm := strings.TrimPrefix(s, "v")
	if norm == "" {
		return SemVer{}, fmt.Errorf("invalid version %q", raw)
	}

	var build string
	if idx := strings.IndexByte(norm, '+'); idx >= 0 {
		build = norm[idx+1:]
		if build == "" {
			return SemVer{}, fmt.Errorf("invalid build metadata in %q", raw)
		}
		norm = norm[:idx]
	}

	var suffix string
	if idx := strings.IndexByte(norm, '-'); idx >= 0 {
		suffix = norm[idx+1:]
		if suffix == "" {
			return SemVer{}, fmt.Errorf("invalid prerelease in %q", raw)
		}
		norm = norm[:idx]
	}

	core := strings.Split(norm, ".")
	if len(core) != 3 {
		return SemVer{}, fmt.Errorf("invalid version %q: expected MAJOR.MINOR.PATCH", raw)
	}
	major, err := parseNonNegInt(core[0])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid major version in %q", raw)
	}
	minor, err := parseNonNegInt(core[1])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid minor version in %q", raw)
	}
	patch, err := parseNonNegInt(core[2])
	if err != nil {
		return SemVer{}, fmt.Errorf("invalid patch version in %q", raw)
	}

	v := SemVer{
		Raw:   strings.TrimPrefix(s, "v"),
		Major: major,
		Minor: minor,
		Patch: patch,
		Build: build,
	}

	if suffix != "" {
		parts := strings.Split(suffix, ".")
		for _, p := range parts {
			if p == "" {
				return SemVer{}, fmt.Errorf("empty prerelease identifier in %q", raw)
			}
		}
		// Treat -hotfix.N (and -hotfix) as a post-release hotfix on MAJOR.MINOR.PATCH.
		if strings.EqualFold(parts[0], "hotfix") {
			if len(parts) == 1 {
				v.Hotfix = 1
			} else if n, err := parseNonNegInt(parts[1]); err == nil && n > 0 {
				v.Hotfix = n
				if len(parts) > 2 {
					v.Prerelease = parts[2:]
				}
			} else {
				v.Prerelease = parts
			}
		} else {
			v.Prerelease = parts
		}
	}

	return v, nil
}

func parseNonNegInt(s string) (int, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, errors.New("invalid integer")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("non-digit")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, errors.New("out of range")
	}
	return n, nil
}

// IsPrerelease reports whether the version is a prerelease (alpha/beta/rc).
// Post-release hotfixes like 2.2.1-hotfix.1 are considered stable releases.
func (v SemVer) IsPrerelease() bool {
	return len(v.Prerelease) > 0
}

// IsStable reports whether the version is a stable release (including hotfixes).
func (v SemVer) IsStable() bool {
	return !v.IsPrerelease()
}

// String returns the normalized version string without a leading "v".
func (v SemVer) String() string {
	if v.Raw != "" {
		return v.Raw
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Compare compares two versions and returns -1 if a < b, 0 if a == b, +1 if a > b.
// Ordering for the same MAJOR.MINOR.PATCH:
//
//	prerelease (-alpha/-beta/-rc) < release < hotfix (-hotfix.1 < -hotfix.2)
func Compare(a, b SemVer) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmpInt(a.Patch, b.Patch); c != 0 {
		return c
	}
	// Compare hotfix rank: 0 (no hotfix) vs >0 (post-release hotfix).
	if c := cmpInt(a.Hotfix, b.Hotfix); c != 0 {
		return c
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

func comparePrerelease(a, b []string) int {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	if len(a) == 0 {
		return 1 // release > prerelease
	}
	if len(b) == 0 {
		return -1 // prerelease < release
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] == b[i] {
			continue
		}
		ai, aNum := parsePreInt(a[i])
		bi, bNum := parsePreInt(b[i])
		switch {
		case aNum && bNum:
			return cmpInt(ai, bi)
		case aNum:
			return -1 // numeric identifiers always have lower precedence than non-numeric
		case bNum:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(a), len(b))
}

func parsePreInt(s string) (int, bool) {
	n, err := parseNonNegInt(s)
	return n, err == nil
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// IsPatchUpdate reports whether candidate is a newer stable patch/hotfix within the same MAJOR.MINOR.
func IsPatchUpdate(current, candidate SemVer) bool {
	return Compare(candidate, current) > 0 &&
		candidate.IsStable() &&
		candidate.Major == current.Major &&
		candidate.Minor == current.Minor
}

// IsStableUpdate reports whether candidate is any newer stable release.
func IsStableUpdate(current, candidate SemVer) bool {
	return Compare(candidate, current) > 0 && candidate.IsStable()
}
