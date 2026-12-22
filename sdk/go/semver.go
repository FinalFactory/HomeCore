package sdk

import (
	"fmt"
	"strconv"
	"strings"
)

// CoreCompatibility describes how a running Core version compares against a
// module's required dependencies.core_version constraint.
type CoreCompatibility string

const (
	CoreCompatOK      CoreCompatibility = "ok"
	CoreCompatTooLow  CoreCompatibility = "core_too_low"
	CoreCompatTooHigh CoreCompatibility = "core_too_high"
)

type semver struct {
	major, minor, patch int
	pre                 string
}

func parseSemver(raw string) (semver, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return semver{}, fmt.Errorf("empty version")
	}
	if main, _, hasBuild := strings.Cut(s, "+"); hasBuild {
		s = main
	}
	pre := ""
	if main, p, hasPre := strings.Cut(s, "-"); hasPre {
		s = main
		pre = p
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre}, nil
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	// Release > prerelease of same numeric version (e.g. 0.2.0 > 0.2.0-rc.1).
	if a.pre == b.pre {
		return 0
	}
	if a.pre == "" {
		return 1
	}
	if b.pre == "" {
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

type versionClause struct {
	op  string
	ver semver
}

func parseCoreConstraint(constraint string) ([]versionClause, error) {
	c := strings.TrimSpace(constraint)
	if c == "" {
		return nil, nil
	}
	tokens := strings.FieldsFunc(c, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ','
	})
	clauses := make([]versionClause, 0, len(tokens))
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		switch {
		case strings.HasPrefix(tok, ">="):
			v, err := parseSemver(tok[2:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: ">=", ver: v})
		case strings.HasPrefix(tok, "<="):
			v, err := parseSemver(tok[2:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: "<=", ver: v})
		case strings.HasPrefix(tok, ">"):
			v, err := parseSemver(tok[1:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: ">", ver: v})
		case strings.HasPrefix(tok, "<"):
			v, err := parseSemver(tok[1:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: "<", ver: v})
		case strings.HasPrefix(tok, "^"):
			v, err := parseSemver(tok[1:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			var upper semver
			switch {
			case v.major > 0:
				upper = semver{major: v.major + 1}
			case v.minor > 0:
				upper = semver{major: 0, minor: v.minor + 1}
			default:
				upper = semver{major: 0, minor: 0, patch: v.patch + 1}
			}
			clauses = append(clauses, versionClause{op: ">=", ver: v}, versionClause{op: "<", ver: upper})
		case strings.HasPrefix(tok, "~"):
			v, err := parseSemver(tok[1:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			upper := semver{major: v.major, minor: v.minor + 1}
			clauses = append(clauses, versionClause{op: ">=", ver: v}, versionClause{op: "<", ver: upper})
		case strings.HasPrefix(tok, "="):
			v, err := parseSemver(tok[1:])
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: "=", ver: v})
		default:
			v, err := parseSemver(tok)
			if err != nil {
				return nil, fmt.Errorf("invalid core_version %q: %w", constraint, err)
			}
			clauses = append(clauses, versionClause{op: "=", ver: v})
		}
	}
	if len(clauses) == 0 {
		return nil, fmt.Errorf("empty core_version constraint")
	}
	return clauses, nil
}

// ValidateCoreVersionConstraint validates a module's dependencies.core_version string.
func ValidateCoreVersionConstraint(constraint string) error {
	_, err := parseCoreConstraint(constraint)
	return err
}

// CompareSemver compares two semver strings (with optional leading "v").
// Returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareSemver(a, b string) (int, error) {
	va, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	vb, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	return compareSemver(va, vb), nil
}

// CheckCoreVersion compares the running Core semver against a module's
// dependencies.core_version constraint (e.g. ">=0.2.0 <0.3.0").
// An empty constraint is always compatible.
func CheckCoreVersion(coreVersion, constraint string) (CoreCompatibility, error) {
	if strings.TrimSpace(constraint) == "" {
		return CoreCompatOK, nil
	}
	clauses, err := parseCoreConstraint(constraint)
	if err != nil {
		return CoreCompatOK, err
	}
	cur, err := parseSemver(coreVersion)
	if err != nil {
		return CoreCompatOK, err
	}
	for _, cl := range clauses {
		cmp := compareSemver(cur, cl.ver)
		switch cl.op {
		case ">=":
			if cmp < 0 {
				return CoreCompatTooLow, nil
			}
		case ">":
			if cmp <= 0 {
				return CoreCompatTooLow, nil
			}
		case "<=":
			if cmp > 0 {
				return CoreCompatTooHigh, nil
			}
		case "<":
			if cmp >= 0 {
				return CoreCompatTooHigh, nil
			}
		case "=":
			if cmp < 0 {
				return CoreCompatTooLow, nil
			}
			if cmp > 0 {
				return CoreCompatTooHigh, nil
			}
		}
	}
	return CoreCompatOK, nil
}
