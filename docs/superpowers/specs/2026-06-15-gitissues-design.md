# GitIssues — Org-Wide Git-Native Issue Tracker

**Date:** 2026-06-15
**Status:** Draft → Plan
**Owner:** TeamMavericKX

## 1. Problem

GitHub Issues work, but the org (TeamMavericKX) runs 26+ public + 8 private repos with hardcore systems/security/distributed DNA. Issues live on a third-party SaaS, are tied to GitHub accounts, and have no git-native audit trail. The org's identity is already SSH keys — issues should speak that language.

## 2. Goal

A **git-native** issue tracker that lives entirely in git, signed by SSH keys, replicable via `git fetch`, queryable via a Go TUI. The org's existing identity = issue identity. No SaaS dependency.

## 3. Non-Goals (v1)

- No GitHub Issues sync (mirror only, future)
- No web UI (TUI only)
- No org-level RBAC beyond member allowlist
- No labels/triage automation (manual for v1)

## 4. Architecture

### 4.1 Storage

A **single meta-repo** holds the org's issue branch:

- Meta-repo: `TeamMavericKX/.gitissues` (private)
- Org branch: `refs/heads/issues-org` (short form: `issues-org`)
- Layout on that branch:
  ```
  _config.toml
  _members/<login>.pub
  <repo-name>/
    <issue-id>-<slug>/
      issue.toml        # signed, immutable after first commit
      comments/
        0001.toml       # signed
      state             # open | closed (signed)
  ```

### 4.2 Identity

- SSH Ed25519 keys only
- Public keys stored at `_members/<login>.pub` (filename = GH login)
- `gitissues whoami` reads `~/.ssh/id_ed25519.pub`, matches against `_members/`, returns login
- Every commit on `refs/heads/issues-org` MUST be signed with a member's key
- `gitissues verify` walks the commit chain, fails on any unsigned / non-member commit

### 4.3 Components

```
gitissues (Go binary, single static file)
├── cmd/                    cobra commands
│   ├── init.go             bootstrap org repo + branch
│   ├── new.go              create issue
│   ├── list.go             TUI list with filter
│   ├── show.go             render issue thread
│   ├── comment.go          append comment
│   ├── close.go            flip state
│   ├── sync.go             multi-remote fetch + rebase
│   ├── mirror.go           add/remove/list mirrors
│   ├── whoami.go           resolve identity
│   └── verify.go           audit signature chain
├── internal/
│   ├── issue/              Issue + Comment model, TOML marshal
│   ├── store/              .issues/ branch ops via go-git + shelling
│   ├── identity/           SSH pubkey parsing, allowlist match
│   ├── crypto/             signature verification (go ssh)
│   ├── tenant/             config.toml parse
│   └── tui/                Bubble Tea list + detail views
└── testdata/               fixture repos for integration tests
```

### 4.4 Commands (v1 surface)

| Command | Purpose |
|---|---|
| `gitissues init` | Clone meta-repo into `.git/issues/org`, write local config |
| `gitissues new` | Interactive: pick repo, title, body, labels, assignees |
| `gitissues list [repo]` | TUI: filter by state/author/label, j/k nav, enter to show |
| `gitissues show <id>` | Render issue + comments, signed badges |
| `gitissues comment <id>` | Append comment |
| `gitissues close <id>` | Sign `state=closed` |
| `gitissues sync` | Fetch all mirrors, fast-forward if linear, verify sigs |
| `gitissues mirror add <remote>` | Add a remote to the org branch's fetch list |
| `gitissues whoami` | Print resolved login |
| `gitissues verify` | Walk `refs/heads/issues-org`, check every commit sig |

### 4.5 Sync Model

- Linear, append-only. Issues are immutable after first commit. Comments append. State is a single signed file.
- Multi-remote: `git fetch` against all configured mirrors, fast-forward only.
- Conflicts: impossible by design (append-only). If two members race, both commits land, one wins as "latest" per tree position.
- Mirrors can be any remote holding a copy of the meta-repo (backup, edge node, member laptop).

### 4.6 Security

- Ed25519 SSH signatures only (drop DSA, RSA < 4096)
- Member allowlist via `_members/`
- Unsigned commits: rejected client-side, warned client-side on verify
- `gitissues verify` exits non-zero on any broken sig
- Local config: `~/.config/gitissues/config.toml` (XDG)

### 4.7 Testing

- **Unit:** issue model, identity resolver, signature verifier, store ops (in-memory go-git repo)
- **Integration:** full roundtrip in temp dir — init → new → comment → close → sync between two "remotes"
- **E2E:** real `TeamMavericKX/.gitissues` meta-repo, real GH CLI
- **Coverage target:** ≥ 80% on `internal/`

## 5. Deploy

- Single static Go binary, cross-compile to linux/amd64, linux/arm64, darwin
- Install: `go install`, brew tap (later)
- Bootstrap into org: `gitissues init --org TeamMavericKX` from any member's machine
- The meta-repo is the org's "source of truth"; mirrors are read-only caches unless explicitly added as writable

## 6. Out-of-Scope / Future

- GH Issues mirror (read + write)
- Web UI
- Org-level RBAC / teams
- Encrypted issues (private within org)
- Mobile-friendly TUI mode

## 7. Open Questions

1. **Meta-repo name:** `TeamMavericKX/.gitissues` (proposed). OK?
2. **GH App for server-side enforcement?** v1 = client-side verify only. App = future.
3. **Labels/triage:** free-form strings for v1, schema enforcement later.

## 8. Acceptance Criteria

- `gitissues whoami` resolves to a member of `TeamMavericKX`
- `gitissues new` creates a real signed commit on `refs/issues/org` in the meta-repo
- `gitissues verify` confirms every commit on the org branch is signed by a current member
- `gitissues sync` pulls from 2+ mirrors without conflict
- All tests pass, ≥ 80% coverage on `internal/`
- Binary builds static, runs on a clean machine with no Go installed
