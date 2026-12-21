package config

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	Version           = "1.4.4"
	DefaultListenAddr = "127.0.0.1:58384"
	DefaultSimAddr    = "127.0.0.1:8385"
	DefaultUserAgent  = "TuxDrive/1.4.4 (Linux)"
)

// Builtin OAuth2 credentials can be injected at build time via -ldflags.
var (
	BuiltinOAuthClientID     = ""
	BuiltinOAuthClientSecret = ""
)

// HasBuiltinOAuth reports whether both built-in OAuth2 credentials are present.
func HasBuiltinOAuth() bool {
	return strings.TrimSpace(BuiltinOAuthClientID) != "" && strings.TrimSpace(BuiltinOAuthClientSecret) != ""
}

// ResolveOAuthCredentials returns the effective OAuth2 client ID, client secret,
// and source ("custom", "builtin", or "none"). Custom credentials take priority.
func ResolveOAuthCredentials(customID, customSecret string) (clientID, clientSecret, source string) {
	cid := strings.TrimSpace(customID)
	csec := strings.TrimSpace(customSecret)
	if cid != "" && csec != "" {
		return cid, csec, "custom"
	}
	if HasBuiltinOAuth() {
		return strings.TrimSpace(BuiltinOAuthClientID), strings.TrimSpace(BuiltinOAuthClientSecret), "builtin"
	}
	return "", "", "none"
}

// ExpandPath expands leading "~" or "~/" to the user's home directory and cleans the path.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

// Paths holds the resolved XDG configuration and data directories.
type Paths struct {
	ConfigDir       string
	DataDir         string
	DefaultSyncRoot string
	DBPath          string
	MasterKeyPath   string
	GlobalIgnore    string
}

// ResolvePaths resolves XDG-compliant directories, allowing overrides via env or explicit args.
func ResolvePaths(configDirOverride, dataDirOverride string) (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}

	cfgDir := strings.TrimSpace(configDirOverride)
	if cfgDir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			cfgDir = filepath.Join(xdg, "tuxdrive")
		} else {
			cfgDir = filepath.Join(home, ".config", "tuxdrive")
		}
	}

	dataDir := strings.TrimSpace(dataDirOverride)
	if dataDir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			dataDir = filepath.Join(xdg, "tuxdrive")
		} else {
			dataDir = filepath.Join(home, ".local", "share", "tuxdrive")
		}
	}

	p := Paths{
		ConfigDir:       cfgDir,
		DataDir:         dataDir,
		DefaultSyncRoot: filepath.Join(home, "TuxDrive"),
		DBPath:          filepath.Join(dataDir, "state.db"),
		MasterKeyPath:   filepath.Join(cfgDir, "master.key"),
		GlobalIgnore:    filepath.Join(cfgDir, "global.driveignore"),
	}

	if err := os.MkdirAll(p.ConfigDir, 0o700); err != nil {
		return Paths{}, err
	}
	if err := os.MkdirAll(p.DataDir, 0o700); err != nil {
		return Paths{}, err
	}
	_ = os.Chmod(p.ConfigDir, 0o700)
	_ = os.Chmod(p.DataDir, 0o700)

	return p, nil
}
