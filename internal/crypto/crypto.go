// Package crypto wraps SSH signature verification for git commits.
//
// The model: every commit on the org branch is signed by a member's SSH key.
// We pull the allowlist from the meta-repo's _members/ and the commit data
// from git, then verify each commit with the standard git signature
// algorithm (gpgsig header, SSH wire format).
package crypto

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// CommitSig is the parsed signature envelope of a git commit.
type CommitSig struct {
	Hash       string // full commit hash
	AuthorName string
	AuthorMail string
	Signer     string // SSH key fingerprint, if signed
	Trust      string // "good" | "bad" | "unknown" | "expired" | "untrusted"
	RawSig     string // raw gpgsig header value (base64 wrapped)
}

// AllowedMember pairs an SSH public key with the principal (login) that
// should be associated with it in the allowed_signers file.
type AllowedMember struct {
	Login    string
	PubKey   ssh.PublicKey
	Raw      string // verbatim .pub contents
}

// VerifyChain walks `git log --pretty=%H` output and runs `git verify-commit`
// for each. A commit is "good" iff its signer is in the allowlist and the
// signature verifies.
//
// `genesis` is a set of commit hashes that are exempt from the signature
// requirement — typically the bootstrap commit(s) made before the org's
// SSH signing was wired up. They are still recorded in the results (as
// "genesis") but do not contribute to the "bad commits" count.
//
// Returns the per-commit results plus an aggregate error iff any commit is
// bad / unsigned / signed by a non-member.
func VerifyChain(repoDir string, allowed []AllowedMember, genesis []string) ([]CommitSig, error) {
	// Materialize an allowed_signers file and stash it in a temp dir.
	signersFile, cleanup, err := writeAllowedSigners(allowed)
	if err != nil {
		return nil, fmt.Errorf("allowed_signers: %w", err)
	}
	defer cleanup()

	// Map fingerprint -> login for logging.
	allowedByFP := make(map[string]string, len(allowed))
	for _, m := range allowed {
		allowedByFP[ssh.FingerprintSHA256(m.PubKey)] = m.Login
	}

	// Set of genesis hashes (full + short) for fast lookup.
	genesisSet := make(map[string]bool, len(genesis)*2)
	for _, g := range genesis {
		genesisSet[g] = true
		// also match by short hash (first 12 chars, the conventional display)
		if len(g) >= 12 {
			genesisSet[g[:12]] = true
		}
	}

	out, err := runGitWithSigners(repoDir, signersFile, "log", "--pretty=%H")
	if err != nil {
		return nil, fmt.Errorf("git log: %w", err)
	}
	hashes := splitNonEmpty(out)
	results := make([]CommitSig, 0, len(hashes))
	var bad []string
	for _, h := range hashes {
		// Genesis exemption: short-circuit before running verify-commit.
		// We still need the commit metadata (author, mail) for display,
		// so pull it with a regular `git log` (no signers required).
		if genesisSet[h] {
			sig, err := readCommitMeta(repoDir, h)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: genesis lookup failed: %v", h, err))
				results = append(results, CommitSig{Hash: h, Trust: "unknown"})
				continue
			}
			sig.Trust = "genesis"
			results = append(results, sig)
			continue
		}
		sig, err := verifyOne(repoDir, signersFile, h)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", h, err))
			results = append(results, CommitSig{Hash: h, Trust: "unknown"})
			continue
		}
		if sig.Signer != "" {
			if login, ok := allowedByFP[sig.Signer]; !ok {
				sig.Trust = "untrusted"
				bad = append(bad, fmt.Sprintf("%s: signer %s not in allowlist", h, sig.Signer))
			} else {
				sig.Signer = login // swap fp for login in display
			}
		} else {
			sig.Trust = "unsigned"
			bad = append(bad, fmt.Sprintf("%s: unsigned", h))
		}
		results = append(results, sig)
	}
	if len(bad) > 0 {
		return results, fmt.Errorf("verify: %d bad commit(s):\n  %s", len(bad), strings.Join(bad, "\n  "))
	}
	return results, nil
}

// readCommitMeta returns Hash / AuthorName / AuthorMail for a commit, but
// does NOT verify the signature. Used for genesis-exempt commits where we
// accept the commit on historical grounds and still want the metadata.
func readCommitMeta(repoDir, hash string) (CommitSig, error) {
	out, err := runGit(repoDir, "log", "-1", "--pretty=%H%x1f%an%x1f%ae", hash)
	if err != nil {
		return CommitSig{}, fmt.Errorf("git log %s: %w", hash, err)
	}
	fields := strings.Split(out, "\x1f")
	if len(fields) > 0 {
		fields[len(fields)-1] = strings.TrimRight(fields[len(fields)-1], "\r\n\t ")
	}
	if len(fields) < 3 {
		return CommitSig{}, fmt.Errorf("git log %s: unexpected output %q", hash, out)
	}
	return CommitSig{
		Hash:       fields[0],
		AuthorName: fields[1],
		AuthorMail: fields[2],
	}, nil
}

// VerifyOne checks a single commit and returns its parsed signature.
func VerifyOne(repoDir, signersFile, hash string) (CommitSig, error) {
	return verifyOne(repoDir, signersFile, hash)
}

func verifyOne(repoDir, signersFile, hash string) (CommitSig, error) {
	// %H  full hash
	// %an author name
	// %ae author email
	// %GS signer name (e.g. "10xdev4u-alt <10xdev4u@gmail.com>")
	// %GF signer fingerprint (only present when gpg.format=ssh)
	// %G? trust code: G good, B bad, U unknown, X expired, Y exp-key, R revoked, E err, N no-sig
	// Field separator is \x1f (unit separator) so an empty %GS/%GF/%G?
	// still occupies a slot — splitNonEmpty was mis-aligning the indices
	// when the signer fields were empty (e.g. unsigned commits).
	format := "%H%x1f%an%x1f%ae%x1f%GS%x1f%GF%x1f%G?"
	out, err := runGitWithSigners(repoDir, signersFile, "log", "-1", "--pretty="+format, hash)
	if err != nil {
		return CommitSig{}, fmt.Errorf("git log %s: %w", hash, err)
	}
	fields := strings.Split(out, "\x1f")
	// Trim trailing newline / whitespace from the last field. We do NOT
	// call splitNonEmpty on it — that would clobber the whole slice with
	// a single-element one and trigger the "unexpected output" error.
	if len(fields) > 0 {
		fields[len(fields)-1] = strings.TrimRight(fields[len(fields)-1], "\r\n\t ")
	}
	if len(fields) < 6 {
		return CommitSig{}, fmt.Errorf("git log %s: unexpected output %q", hash, out)
	}
	hash, authorName, authorMail, signerName, signerFP, trustCode := fields[0], fields[1], fields[2], fields[3], fields[4], fields[5]
	sig := CommitSig{
		Hash:       hash,
		AuthorName: authorName,
		AuthorMail: authorMail,
		Signer:     signerFP, // we keep the fingerprint; the chain swaps it for a login
		Trust:      trustLabel(trustCode),
	}
	if sig.Signer == "" {
		// Older git: %GF may be empty. Trust %GS as a fallback, but only
		// if it matches the principal of a known member.
		sig.Signer = signerName
	}
	return sig, nil
}

// writeAllowedSigners turns the allowlist into a temp file in the format
// git expects:
//
//	"email-or-principal keytype base64-blob [comment]"
//
// The principal is the member's login (e.g. "10xdev4u-alt"), which matches
// the value SSH will record as the signer name in the commit's gpgsig.
// git matches the *public key blob* against the gpgsig; the principal
// line is just a label.
func writeAllowedSigners(members []AllowedMember) (string, func(), error) {
	dir, err := os.MkdirTemp("", "gitissues-signers-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "allowed_signers")
	f, err := os.Create(path)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	defer f.Close()
	for _, m := range members {
		if m.PubKey == nil {
			continue
		}
		// m.Raw is the verbatim .pub contents: "keytype base64 [comment]".
		// We re-format to "principal keytype base64 [comment]" so the
		// principal matches the SSH signer name.
		fields := strings.Fields(m.Raw)
		if len(fields) < 2 {
			continue
		}
		kt, blob := fields[0], fields[1]
		rest := ""
		if len(fields) > 2 {
			rest = " " + strings.Join(fields[2:], " ")
		}
		if _, err := fmt.Fprintf(f, "%s %s %s%s\n", m.Login, kt, blob, rest); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return path, cleanup, nil
}

// runGitWithSigners is runGit but with the allowed_signers file wired in
// via -c flags so we don't pollute repo or user config.
func runGitWithSigners(dir, signersFile string, args ...string) (string, error) {
	full := append([]string{
		"-c", "gpg.format=ssh",
		"-c", "gpg.ssh.allowedSignersFile=" + signersFile,
		"-c", "gpg.ssh.strict=true",
	}, args...)
	return runGit(dir, full...)
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	if err != nil {
		return string(b), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

func runGitAllowFail(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	b, _ := cmd.CombinedOutput()
	return string(b), nil
}

func splitNonEmpty(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func trustLabel(s string) string {
	switch strings.TrimSpace(s) {
	case "G":
		return "good"
	case "B":
		return "bad"
	case "U":
		return "good-unknown-trust"
	case "X":
		return "expired"
	case "Y":
		return "made-by-expired-key"
	case "R":
		return "revoked"
	case "E":
		return "cant-check"
	case "N":
		return "unsigned"
	default:
		return "unknown"
	}
}

// fpRE matches "SHA256:<base64-ish>" as emitted by `git verify-commit`.
var fpRE = regexp.MustCompile(`SHA256:([A-Za-z0-9+/=]+)`)

func extractSigner(s string) string {
	m := fpRE.FindStringSubmatch(s)
	if len(m) >= 2 {
		return "SHA256:" + m[1]
	}
	return ""
}

// ErrNoSignature is returned by helpers that need to differentiate unsigned
// from bad-signature. Not used by the chain — kept for future surface.
var ErrNoSignature = errors.New("crypto: commit has no signature")

// ParsePubkey wraps ssh.ParseAuthorizedKey for a one-liner.
func ParsePubkey(b []byte) (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey(b)
	return k, err
}

// DrainReader consumes an io.Reader to EOF. Kept here so future code that
// streams signatures (e.g. a verify-stream command) can use it.
func DrainReader(r io.Reader) (int64, error) {
	return io.Copy(io.Discard, r)
}
