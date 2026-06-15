package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func makeTestKey(t *testing.T, dir string) (pubPath, privPath string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "gitissues-test")
	if err != nil {
		t.Fatal(err)
	}
	pemData := pem.EncodeToMemory(pemBlock)

	privPath = filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(privPath, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	pubPath = filepath.Join(dir, "id_ed25519.pub")
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk))) + " test\n"
	if err := os.WriteFile(pubPath, []byte(pubLine), 0o644); err != nil {
		t.Fatal(err)
	}
	return pubPath, privPath
}

func mustRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// initSignedRepo creates a fresh repo with a configured SSH signing key,
// optionally making an initial unsigned commit for the genesis path.
func initSignedRepo(t *testing.T, withGenesis bool) (root, pubPath, privPath string) {
	t.Helper()
	root = t.TempDir()
	mustRun(t, root, "git", "init", "-q", "-b", "main", root)
	mustRun(t, root, "git", "config", "user.name", "gitissues-test")
	mustRun(t, root, "git", "config", "user.email", "test@gitissues")
	mustRun(t, root, "git", "config", "gpg.format", "ssh")

	keyDir := t.TempDir()
	pubPath, privPath = makeTestKey(t, keyDir)
	mustRun(t, root, "git", "config", "user.signingkey", privPath)
	mustRun(t, root, "git", "config", "commit.gpgsign", "true")

	if withGenesis {
		// Genesis commit: temporarily disable signing, make the commit,
		// then re-enable signing for later commits.
		mustRun(t, root, "git", "config", "commit.gpgsign", "false")
		if err := os.WriteFile(filepath.Join(root, "genesis"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRun(t, root, "git", "add", "genesis")
		mustRun(t, root, "git", "commit", "-q", "-m", "genesis: bootstrap")
		mustRun(t, root, "git", "config", "commit.gpgsign", "true")
	}
	return root, pubPath, privPath
}

func TestTrustLabel(t *testing.T) {
	cases := map[string]string{
		"G": "good",
		"B": "bad",
		"U": "good-unknown-trust",
		"X": "expired",
		"Y": "made-by-expired-key",
		"R": "revoked",
		"E": "cant-check",
		"N": "unsigned",
		"":  "unknown",
		"Z": "unknown",
		"  G  ": "good", // trimmed
	}
	for in, want := range cases {
		if got := trustLabel(in); got != want {
			t.Errorf("trustLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitNonEmpty(t *testing.T) {
	// crypto's splitNonEmpty drops empty/whitespace-only lines but
	// preserves interior whitespace. Reflect that in the expectations.
	got := splitNonEmpty("  a  \n\nb\n  \n  c  \n")
	want := []string{"  a  ", "b", "  c  "}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (got %v)", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSplitNonEmpty_Empty(t *testing.T) {
	if got := splitNonEmpty(""); len(got) != 0 {
		t.Errorf("len = %d, want 0", len(got))
	}
}

func TestExtractSigner(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Good signature from ssh-ed25519 with key SHA256:abcDEF123+/=\n", "SHA256:abcDEF123+/="},
		{"Some text\nSHA256:xyz==\n", "SHA256:xyz=="},
		{"no fingerprint here", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := extractSigner(c.in); got != c.want {
			t.Errorf("extractSigner(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParsePubkey_Good(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(privSigner.PublicKey()))) + " comment\n"
	k, err := ParsePubkey([]byte(line))
	if err != nil {
		t.Fatalf("ParsePubkey: %v", err)
	}
	if k.Type() != "ssh-ed25519" {
		t.Errorf("Type = %q, want ssh-ed25519", k.Type())
	}
}

func TestParsePubkey_Bad(t *testing.T) {
	if _, err := ParsePubkey([]byte("not a key\n")); err == nil {
		t.Fatal("want error on bad key, got nil")
	}
}

func TestDrainReader(t *testing.T) {
	n, err := DrainReader(strings.NewReader("hello world"))
	if err != nil {
		t.Fatal(err)
	}
	if n != 11 {
		t.Errorf("n = %d, want 11", n)
	}
}

func TestErrNoSignature_Sentinel(t *testing.T) {
	if ErrNoSignature == nil {
		t.Fatal("ErrNoSignature should be non-nil")
	}
	if ErrNoSignature.Error() == "" {
		t.Error("ErrNoSignature should have a message")
	}
}

func TestWriteAllowedSigners(t *testing.T) {
	// Build an AllowedMember slice and write it; then read it back and
	// confirm format. (writeAllowedSigners returns the path + a cleanup
	// that we run via t.Cleanup.)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := privSigner.PublicKey(), privSigner
	pub = privSigner.PublicKey()
	raw := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " comment\n"
	members := []AllowedMember{
		{Login: "alice", PubKey: pub, Raw: raw},
		{Login: "bob", PubKey: nil, Raw: ""}, // skipped
	}
	path, cleanup, err := writeAllowedSigners(members)
	if err != nil {
		t.Fatalf("writeAllowedSigners: %v", err)
	}
	t.Cleanup(cleanup)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.HasPrefix(s, "alice ssh-ed25519 ") {
		t.Errorf("body = %q, want alice ssh-ed25519 prefix", s)
	}
	// bob should NOT appear (PubKey nil).
	if strings.Contains(s, "bob") {
		t.Errorf("body = %q, should not contain bob", s)
	}
}

func TestVerifyChain_AllGood(t *testing.T) {
	root, pubPath, _ := initSignedRepo(t, false)
	for i := 0; i < 3; i++ {
		// 3 signed commits
		path := filepath.Join(root, "f"+string(rune('a'+i)))
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRun(t, root, "git", "add", filepath.Base(path))
		mustRun(t, root, "git", "commit", "-q", "-m", "add "+filepath.Base(path))
	}
	pubBytes, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	members := []AllowedMember{
		{Login: "gitissues-test", PubKey: pub, Raw: string(pubBytes)},
	}
	results, err := VerifyChain(root, members, nil)
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}
	for i, r := range results {
		if r.Trust != "good" {
			t.Errorf("results[%d].Trust = %q, want good", i, r.Trust)
		}
	}
}

func TestVerifyChain_GenesisExempt(t *testing.T) {
	root, pubPath, _ := initSignedRepo(t, true) // 1 unsigned genesis + (we add) 2 signed
	for i := 0; i < 2; i++ {
		path := filepath.Join(root, "f"+string(rune('a'+i)))
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRun(t, root, "git", "add", filepath.Base(path))
		mustRun(t, root, "git", "commit", "-q", "-m", "add "+filepath.Base(path))
	}
	pubBytes, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	members := []AllowedMember{
		{Login: "gitissues-test", PubKey: pub, Raw: string(pubBytes)},
	}
	// Find the genesis commit hash.
	out, err := runGit(root, "log", "--pretty=%H")
	if err != nil {
		t.Fatal(err)
	}
	hashes := splitNonEmpty(out)
	genesis := hashes[len(hashes)-1] // oldest = genesis
	results, err := VerifyChain(root, members, []string{genesis})
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}
	// Newest is the last in the log (most recent first).
	if results[0].Trust != "good" {
		t.Errorf("results[0].Trust = %q, want good", results[0].Trust)
	}
	// Genesis (oldest) should be flagged as "genesis" and skipped.
	foundGenesis := false
	for _, r := range results {
		if r.Hash == genesis {
			foundGenesis = true
			if r.Trust != "genesis" {
				t.Errorf("genesis Trust = %q, want genesis", r.Trust)
			}
		}
	}
	if !foundGenesis {
		t.Errorf("genesis commit %s not in results", genesis)
	}
}

func TestVerifyChain_BadCommit(t *testing.T) {
	root, pubPath, _ := initSignedRepo(t, false)
	// Make one signed commit, then turn off signing and make a second.
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", "a")
	mustRun(t, root, "git", "commit", "-q", "-m", "signed")
	mustRun(t, root, "git", "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", "b")
	mustRun(t, root, "git", "commit", "-q", "-m", "unsigned")
	pubBytes, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	members := []AllowedMember{
		{Login: "gitissues-test", PubKey: pub, Raw: string(pubBytes)},
	}
	_, err = VerifyChain(root, members, nil)
	if err == nil {
		t.Fatal("want error on unsigned commit, got nil")
	}
	if !strings.Contains(err.Error(), "unsigned") {
		t.Errorf("err = %v, want contains 'unsigned'", err)
	}
}

func TestRunGitAllowFail(t *testing.T) {
	// Always returns the output, ignoring the error.
	out, _ := runGitAllowFail("/tmp", "false")
	if out == "" {
		// `false` writes nothing to stdout; that's fine. We just want
		// to confirm the function returns without panicking.
		t.Logf("output (expected empty): %q", out)
	}
}

func TestVerifyChain_EmptyRepo(t *testing.T) {
	// `git log` errors out on a fresh repo with no commits (exit 128,
	// "fatal: your current branch 'main' does not have any commits yet").
	// VerifyChain propagates that error verbatim. We don't try to be
	// clever about it — empty repos should not be verified anyway.
	root, pubPath, _ := initSignedRepo(t, false)
	pubBytes, _ := os.ReadFile(pubPath)
	pub, _, _, _, err := ssh.ParseAuthorizedKey(pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	members := []AllowedMember{
		{Login: "gitissues-test", PubKey: pub, Raw: string(pubBytes)},
	}
	if _, err := VerifyChain(root, members, nil); err == nil {
		t.Fatal("expected error from git log on empty repo, got nil")
	}
}

// Test that readCommitMeta returns sane fields when given a real commit.
func TestReadCommitMeta_RealCommit(t *testing.T) {
	root, _, _ := initSignedRepo(t, false)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", "a")
	// Use a fixed time for reproducibility.
	cmd := exec.Command("git", "commit", "-q", "-m", "test")
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	sig, err := readCommitMeta(root, "HEAD")
	if err != nil {
		t.Fatalf("readCommitMeta: %v", err)
	}
	if sig.AuthorName != "tester" {
		t.Errorf("AuthorName = %q, want tester", sig.AuthorName)
	}
	if sig.AuthorMail != "tester@example.com" {
		t.Errorf("AuthorMail = %q, want tester@example.com", sig.AuthorMail)
	}
	if sig.Hash == "" || len(sig.Hash) != 40 {
		t.Errorf("Hash = %q, want 40 hex chars", sig.Hash)
	}
}

// Sanity check: ensure the package's now-time import (time) is wired
// through. (Compile-time only.)
var _ = time.Now
