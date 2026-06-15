package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// makeKey returns an in-memory ed25519 key serialized to authorized_keys
// format ("ssh-ed25519 AAAA... [comment]"). We generate the key in the
// test so tests don't depend on the host's real ~/.ssh/ directory.
func makeKey(t *testing.T, comment string) (ssh.PublicKey, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}
	ak, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("wrap ssh public key: %v", err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(ak))) + " " + comment + "\n"
	return ak, line
}

func TestLoadMembers_SortsByLogin(t *testing.T) {
	dir := t.TempDir()
	keys := map[string]string{}
	for _, login := range []string{"zeta", "alpha", "mu"} {
		_, line := makeKey(t, login+"@host")
		keys[login] = line
	}
	// Write them in non-alphabetical order to make sure sorting wins.
	for _, login := range []string{"zeta", "alpha", "mu"} {
		if err := os.WriteFile(filepath.Join(dir, login+".pub"), []byte(keys[login]), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	r := New(dir, "")
	members, err := r.LoadMembers()
	if err != nil {
		t.Fatalf("LoadMembers: %v", err)
	}
	if len(members) != 3 {
		t.Fatalf("len(members) = %d, want 3", len(members))
	}
	want := []string{"alpha", "mu", "zeta"}
	for i, m := range members {
		if m.Login != want[i] {
			t.Errorf("members[%d].Login = %q, want %q", i, m.Login, want[i])
		}
		if m.FPR == "" {
			t.Errorf("members[%d].FPR empty", i)
		}
		if m.PublicKey == nil {
			t.Errorf("members[%d].PublicKey nil", i)
		}
	}
}

func TestLoadMembers_IgnoresNonPubFiles(t *testing.T) {
	dir := t.TempDir()
	_, line := makeKey(t, "host")
	if err := os.WriteFile(filepath.Join(dir, "alice.pub"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".placeholder"), []byte("ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	r := New(dir, "")
	members, err := r.LoadMembers()
	if err != nil {
		t.Fatalf("LoadMembers: %v", err)
	}
	if len(members) != 1 {
		t.Fatalf("len(members) = %d, want 1 (non-pub files should be skipped)", len(members))
	}
	if members[0].Login != "alice" {
		t.Errorf("members[0].Login = %q, want alice", members[0].Login)
	}
}

func TestLoadMembers_MissingDir(t *testing.T) {
	r := New("/path/that/definitely/does/not/exist", "")
	if _, err := r.LoadMembers(); err == nil {
		t.Fatal("LoadMembers on missing dir: want error, got nil")
	}
}

func TestLocalKey_ExplicitPath(t *testing.T) {
	dir := t.TempDir()
	_, line := makeKey(t, "explicit@host")
	p := filepath.Join(dir, "explicit.pub")
	if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	k, gotPath, err := LocalKey(p)
	if err != nil {
		t.Fatalf("LocalKey: %v", err)
	}
	if gotPath != p {
		t.Errorf("path = %q, want %q", gotPath, p)
	}
	if k == nil {
		t.Error("returned key is nil")
	}
}

func TestLocalKey_BadPath(t *testing.T) {
	if _, _, err := LocalKey("/no/such/key.pub"); err == nil {
		t.Fatal("LocalKey on missing file: want error, got nil")
	}
}

func TestWhoami_Hit(t *testing.T) {
	dir := t.TempDir()
	k, line := makeKey(t, "whoami-test@host")
	if err := os.WriteFile(filepath.Join(dir, "alice.pub"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	explicit := filepath.Join(dir, "mine.pub")
	if err := os.WriteFile(explicit, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	r := New(dir, explicit)
	m, err := r.Whoami()
	if err != nil {
		t.Fatalf("Whoami: %v", err)
	}
	if m.Login != "alice" {
		t.Errorf("Login = %q, want alice", m.Login)
	}
	if m.FPR != ssh.FingerprintSHA256(k) {
		t.Errorf("FPR = %q, want %q", m.FPR, ssh.FingerprintSHA256(k))
	}
}

func TestWhoami_Miss(t *testing.T) {
	// Two separate dirs: allowlist has only alice, local-key probe uses
	// a different file with a different key (bob). Putting them in the
	// same dir would make `bob` a member of the allowlist too, and the
	// lookup would succeed (matching bob) instead of failing.
	membersDir := t.TempDir()
	keyDir := t.TempDir()
	_, aliceLine := makeKey(t, "alice@host")
	if err := os.WriteFile(filepath.Join(membersDir, "alice.pub"), []byte(aliceLine), 0o644); err != nil {
		t.Fatal(err)
	}
	_, bobLine := makeKey(t, "bob@host")
	bobPath := filepath.Join(keyDir, "bob.pub")
	if err := os.WriteFile(bobPath, []byte(bobLine), 0o644); err != nil {
		t.Fatal(err)
	}

	r := New(membersDir, bobPath)
	_, err := r.Whoami()
	if err != ErrNotMember {
		t.Fatalf("Whoami = %v, want ErrNotMember", err)
	}
}

func TestFingerprint_RawMatchesFormatted(t *testing.T) {
	k, _ := makeKey(t, "x@host")
	if !strings.HasPrefix(Fingerprint(k), "SHA256:") {
		t.Errorf("Fingerprint should be colon-grouped, got %q", Fingerprint(k))
	}
	if len(FingerprintRaw(k)) != 64 {
		t.Errorf("FingerprintRaw should be 64 hex chars, got %d (%q)", len(FingerprintRaw(k)), FingerprintRaw(k))
	}
}

func TestNew_DefaultsMembersDir(t *testing.T) {
	// New with empty members dir should default to "_members".
	r := New("", "")
	if r.MembersDir != "_members" {
		t.Errorf("MembersDir = %q, want _members", r.MembersDir)
	}
}

func TestLoadMembers_BadKey(t *testing.T) {
	// A .pub file with non-SSH content should produce a parse error.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "broken.pub"), []byte("not a real key\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(dir, "")
	if _, err := r.LoadMembers(); err == nil {
		t.Fatal("LoadMembers with bad key: want error, got nil")
	}
}

func TestLocalKey_ProbesDefaults(t *testing.T) {
	// With SSHKeyPath empty, LocalKey probes ~/.ssh/ — redirect HOME
	// to a temp dir and drop a fake id_ed25519.pub there.
	dir := t.TempDir()
	sshDir := filepath.Join(dir, ".ssh")
	if err := os.Mkdir(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, line := makeKey(t, "defaultprobe@host")
	if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519.pub"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)

	k, gotPath, err := LocalKey("")
	if err != nil {
		t.Fatalf("LocalKey: %v", err)
	}
	wantPath := filepath.Join(sshDir, "id_ed25519.pub")
	if gotPath != wantPath {
		t.Errorf("path = %q, want %q", gotPath, wantPath)
	}
	if k == nil {
		t.Error("key is nil")
	}
}

func TestLocalKey_NoMatch(t *testing.T) {
	// HOME points to an empty dir, so no candidate key exists.
	t.Setenv("HOME", t.TempDir())
	if _, _, err := LocalKey(""); err == nil {
		t.Fatal("LocalKey with empty ~/.ssh/: want error, got nil")
	}
}

func TestLocalKey_BadParse(t *testing.T) {
	// File exists but is not a valid authorized_keys line.
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.pub")
	if err := os.WriteFile(p, []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LocalKey(p); err == nil {
		t.Fatal("LocalKey with garbage: want error, got nil")
	}
}
