// Package tenant reads the meta-repo's _config.toml.
package tenant

import (
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
)

// Config is the contents of _config.toml at the root of the org branch.
type Config struct {
	SchemaVersion  int      `toml:"schema_version"`
	Org            string   `toml:"org"`
	DefaultBranch  string   `toml:"default_branch"`
	CreatedBy      string   `toml:"created_by"`
	Mirrors        []string `toml:"mirrors,omitempty"`
	RequireSigned  bool     `toml:"require_signed"`
	AllowedKeyAlgs []string `toml:"allowed_key_algs,omitempty"`
}

// Load reads and validates a _config.toml.
func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	if err := toml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("parse %s: %w", path, err)
	}
	if c.SchemaVersion == 0 {
		return c, fmt.Errorf("%s: schema_version is required", path)
	}
	if c.Org == "" {
		return c, fmt.Errorf("%s: org is required", path)
	}
	if c.DefaultBranch == "" {
		return c, fmt.Errorf("%s: default_branch is required", path)
	}
	return c, nil
}
