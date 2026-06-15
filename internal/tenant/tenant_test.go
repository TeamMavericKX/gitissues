package tenant

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_Good(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", `
schema_version = 1
org = "TeamMavericKX"
default_branch = "issues-org"
created_by = "10xdev4u-alt"
require_signed = true
mirrors = ["git@github.com:TeamMavericKX/.gitissues.git"]
allowed_key_algs = ["ssh-ed25519"]
`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.SchemaVersion != 1 {
		t.Errorf("SchemaVersion = %d, want 1", c.SchemaVersion)
	}
	if c.Org != "TeamMavericKX" {
		t.Errorf("Org = %q, want TeamMavericKX", c.Org)
	}
	if c.DefaultBranch != "issues-org" {
		t.Errorf("DefaultBranch = %q, want issues-org", c.DefaultBranch)
	}
	if c.CreatedBy != "10xdev4u-alt" {
		t.Errorf("CreatedBy = %q, want 10xdev4u-alt", c.CreatedBy)
	}
	if !c.RequireSigned {
		t.Error("RequireSigned = false, want true")
	}
	if len(c.Mirrors) != 1 || c.Mirrors[0] != "git@github.com:TeamMavericKX/.gitissues.git" {
		t.Errorf("Mirrors = %v, want one entry", c.Mirrors)
	}
	if len(c.AllowedKeyAlgs) != 1 || c.AllowedKeyAlgs[0] != "ssh-ed25519" {
		t.Errorf("AllowedKeyAlgs = %v, want [ssh-ed25519]", c.AllowedKeyAlgs)
	}
}

func TestLoad_OptionalFieldsDefault(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", `
schema_version = 1
org = "x"
default_branch = "issues-org"
`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.RequireSigned {
		t.Error("RequireSigned should default to false")
	}
	if len(c.Mirrors) != 0 {
		t.Errorf("Mirrors = %v, want empty", c.Mirrors)
	}
}

func TestLoad_MissingSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", `
org = "x"
default_branch = "issues-org"
`)
	_, err := Load(p)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "schema_version") {
		t.Errorf("err = %v, want schema_version", err)
	}
}

func TestLoad_MissingOrg(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", `
schema_version = 1
default_branch = "issues-org"
`)
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "org is required") {
		t.Errorf("err = %v, want org is required", err)
	}
}

func TestLoad_MissingDefaultBranch(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", `
schema_version = 1
org = "x"
`)
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "default_branch") {
		t.Errorf("err = %v, want default_branch is required", err)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/path/that/does/not/exist/_config.toml")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_BadTOML(t *testing.T) {
	dir := t.TempDir()
	p := writeFile(t, dir, "_config.toml", "this is = = not valid toml ===")
	_, err := Load(p)
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
	if !strings.Contains(err.Error(), "parse") {
		t.Errorf("err = %v, want parse error", err)
	}
}
