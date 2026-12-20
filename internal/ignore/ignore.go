package ignore

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Matcher evaluates .driveignore rules against relative paths.
type Matcher struct {
	patterns []string
}

// NewMatcher builds a Matcher from global and per-account ignore pattern texts.
func NewMatcher(sources ...string) *Matcher {
	var patterns []string
	for _, src := range sources {
		for _, line := range strings.Split(src, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.ReplaceAll(line, "\\", "/")
			patterns = append(patterns, line)
		}
	}
	return &Matcher{patterns: patterns}
}

// LoadAccountMatcher combines global patterns with <localRoot>/.driveignore.
func LoadAccountMatcher(globalPatterns, localRoot string) *Matcher {
	var localText string
	if localRoot != "" {
		if b, err := os.ReadFile(filepath.Join(localRoot, ".driveignore")); err == nil {
			localText = string(b)
		}
	}
	return NewMatcher(globalPatterns, localText)
}

// ShouldIgnore reports whether relPath (slash-separated, relative to account root) must be skipped.
func (m *Matcher) ShouldIgnore(relPath string) bool {
	rel := strings.Trim(path.Clean("/"+strings.ReplaceAll(relPath, "\\", "/")), "/")
	if rel == "" || rel == "." {
		return false
	}

	// Always ignore internal TuxDrive directories, temp files, and .driveignore itself.
	parts := strings.Split(rel, "/")
	base := parts[len(parts)-1]
	if parts[0] == ".tuxdrive" || base == ".driveignore" || strings.HasPrefix(base, ".tuxdrive.tmp.") {
		return true
	}
	for _, p := range parts {
		if p == ".tuxdrive" || strings.HasPrefix(p, ".tuxdrive.tmp.") {
			return true
		}
	}

	if m == nil {
		return false
	}
	for _, pat := range m.patterns {
		if matchPattern(pat, rel, parts, base) {
			return true
		}
	}
	return false
}

func matchPattern(pat, rel string, parts []string, base string) bool {
	pat = strings.TrimPrefix(pat, "/")
	if strings.HasSuffix(pat, "/**") {
		prefix := strings.TrimSuffix(pat, "/**")
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
		for _, seg := range parts {
			if seg == prefix {
				return true
			}
		}
		return false
	}
	if strings.HasSuffix(pat, "/") {
		dirName := strings.TrimSuffix(pat, "/")
		if rel == dirName || strings.HasPrefix(rel, dirName+"/") {
			return true
		}
		for _, seg := range parts {
			if seg == dirName {
				return true
			}
		}
		return false
	}
	if strings.Contains(pat, "/") {
		ok, _ := path.Match(pat, rel)
		return ok
	}
	if ok, _ := path.Match(pat, base); ok {
		return true
	}
	for _, seg := range parts {
		if ok, _ := path.Match(pat, seg); ok {
			return true
		}
	}
	return false
}

// SafeJoin resolves rel inside root and rejects any path traversal or null-byte attempt.
func SafeJoin(root, rel string) (string, error) {
	if strings.ContainsRune(rel, '\x00') {
		return "", errors.New("null byte in path")
	}
	cleanRoot := filepath.Clean(root)
	cleanRel := filepath.FromSlash(strings.TrimLeft(strings.ReplaceAll(rel, "\\", "/"), "/"))
	if cleanRel == "" || cleanRel == "." {
		return cleanRoot, nil
	}
	for _, seg := range strings.Split(cleanRel, string(filepath.Separator)) {
		if seg == ".." {
			return "", errors.New("path traversal rejected")
		}
	}
	target := filepath.Clean(filepath.Join(cleanRoot, cleanRel))
	r, err := filepath.Rel(cleanRoot, target)
	if err != nil {
		return "", err
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", errors.New("resolved path escapes root")
	}
	return target, nil
}
