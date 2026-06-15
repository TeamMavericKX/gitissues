// Package identity resolves an SSH public key on disk to a GitHub login,
// against the org member allowlist stored in the meta-repo at _members/.
package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Member is one entry in the org allowlist.
type Member struct {
	Login     string // GH login, derived from filename
	FPR       string // SHA256 fingerprint of the SSH key
	PublicKey ssh.PublicKey
	Path      string // absolute path of the .pub file
}

// Resolver knows how to read both the local SSH dir and the meta-repo's
// _members/ directory to answer "who am I, and am I in the org?".
type Resolver struct {
	MembersDir string // path to _members/ inside the meta-repo clone
	SSHKeyPath string // explicit path; if "", the resolver probes ~/.ssh/
}

// New returns a Resolver bound to a specific meta-repo clone and SSH key path.
// Empty strings fall back to the defaults below.
func New(membersDir, sshKeyPath string) *Resolver {
	if membersDir == "" {
		membersDir = "_members"
	}
	return &Resolver{MembersDir: membersDir, SSHKeyPath: sshKeyPath}
}

// LoadMembers scans MembersDir and returns one Member per *.pub file.
// Non-pub files (e.g. .placeholder) are silently ignored.
func (r *Resolver) LoadMembers() ([]Member, error) {
	entries, err := os.ReadDir(r.MembersDir)
	if err != nil {
		return nil, fmt.Errorf("read members dir %q: %w", r.MembersDir, err)
	}
	var out []Member
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".pub") {
			continue
		}
		login := strings.TrimSuffix(name, ".pub")
		full := filepath.Join(r.MembersDir, name)
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", full, err)
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey(b)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", full, err)
		}
		out = append(out, Member{
			Login:     login,
			FPR:       ssh.FingerprintSHA256(key),
			PublicKey: key,
			Path:      full,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Login < out[j].Login })
	return out, nil
}

// defaultCandidates are the SSH public key files we probe when SSHKeyPath
// is not set. Order matters: Ed25519 is preferred.
var defaultCandidates = []string{
	"id_ed25519.pub",
	"id_rsa.pub",
	"id_ecdsa.pub",
	"google_compute_engine.pub",
}

// LocalKey reads the user's local SSH public key.
// If path is empty, probes ~/.ssh/ in a fixed preference order.
func LocalKey(path string) (ssh.PublicKey, string, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, "", fmt.Errorf("read %s: %w", path, err)
		}
		k, _, _, _, err := ssh.ParseAuthorizedKey(b)
		if err != nil {
			return nil, "", fmt.Errorf("parse %s: %w", path, err)
		}
		return k, path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	for _, name := range defaultCandidates {
		full := filepath.Join(home, ".ssh", name)
		if b, err := os.ReadFile(full); err == nil {
			k, _, _, _, err := ssh.ParseAuthorizedKey(b)
			if err != nil {
				return nil, "", fmt.Errorf("parse %s: %w", full, err)
			}
			return k, full, nil
		}
	}
	return nil, "", errors.New("no SSH public key found in ~/.ssh/")
}

// Whoami resolves the local SSH key against the allowlist and returns the
// matching Member. If no member matches, the returned error is ErrNotMember.
func (r *Resolver) Whoami() (Member, error) {
	key, path, err := LocalKey(r.SSHKeyPath)
	if err != nil {
		return Member{}, err
	}
	members, err := r.LoadMembers()
	if err != nil {
		return Member{}, err
	}
	fp := ssh.FingerprintSHA256(key)
	for _, m := range members {
		if m.FPR == fp {
			return Member{
				Login:     m.Login,
				FPR:       fp,
				PublicKey: key,
				Path:      path,
			}, nil
		}
	}
	return Member{
		FPR:       fp,
		PublicKey: key,
		Path:      path,
	}, ErrNotMember
}

// ErrNotMember is returned by Whoami when the local key is not in the allowlist.
var ErrNotMember = errors.New("identity: local SSH key is not in the org allowlist")

// Fingerprint returns the SHA256 fingerprint of a public key, in OpenSSH's
// colon-grouped hex format. Useful for log lines and verify output.
func Fingerprint(k ssh.PublicKey) string {
	return ssh.FingerprintSHA256(k)
}

// FingerprintRaw returns the unformatted SHA256 hex digest of a public key.
// Stable across formatting differences; use this for config-level identity.
func FingerprintRaw(k ssh.PublicKey) string {
	sum := sha256.Sum256(k.Marshal())
	return hex.EncodeToString(sum[:])
}
