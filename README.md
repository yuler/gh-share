# gh-share

[![Release](https://github.com/yuler/gh-share/actions/workflows/release.yml/badge.svg)](https://github.com/yuler/gh-share/actions)

GitHub CLI extension (`gh share`) for zero-friction static sharing via GitHub Pages (`<user>/share`).

Share AI conversations, design ideas, code snippets, notes, or media with a single command. No backend, no heavy build pipelines, just semantic HTML + CSS custom properties served directly via GitHub Pages.

## Installation

Standalone binary (macOS / Linux), installed to `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/yuler/gh-share/main/install.sh | sh
```

Environment variables: `GH_SHARE_INSTALL_DIR` (default `~/.local/bin`), `GH_SHARE_VERSION` (default `latest`).

Or as a GitHub CLI extension:

```bash
gh extension install yuler/gh-share
```

### Upgrade

```bash
gh-share upgrade           # latest GitHub Release (checksum verified)
gh-share upgrade --force   # reinstall even if up to date
```

When installed as a gh extension, `upgrade` delegates to `gh extension upgrade share`.

## Quick Start

### 1. Initialize your share repository

Sets up `<your-username>/share` on GitHub, enables GitHub Pages, and clones starter assets to `~/Projects/share`:

```bash
gh share init
```

### 2. Install the Agent Skill globally

Install the embedded `share` skill across agent environments (`~/.agents/skills/share`, `~/.gemini/config/skills/share`, `~/.claude/skills/share`):

```bash
gh share skill install
```

### 3. Share anything

- **Share a code snippet:**
  ```bash
  gh share post worker.go --title "Worker Pool Pattern" --lede "Concurrency demo"
  ```
- **Share a note or idea:**
  ```bash
  echo "# My Idea\n\nContent..." | gh share post --title "Product Vision" --type note
  ```
- **Share an AI conversation or raw HTML:**
  ```bash
  gh share post chat.html --type chat --title "Architecture Refactor Discussion"
  ```
- **Share an image or video:**
  ```bash
  gh share post screenshot.png --type media --title "New UI Layout"
  ```
- **Copy link or open immediately in browser:**
  ```bash
  gh share post snippet.ts --title "Debounce helper" -c -o
  ```

### 4. Private Shares (End-to-End Encrypted)

Publish encrypted shares on your existing GitHub Pages repo with zero external services (AES-256-GCM + Web Crypto API):

```bash
# One-time setup per machine: derive local MasterKey (~/.config/gh-share/master.key, 0600)
# Enter the same master password on any new machine to restore full CLI access.
gh share private init

# Private share with link key (#k=... in URL fragment, never sent to GitHub)
gh share post secret.md --title "Internal Notes" --private

# Private share with a per-post password (plus owner master-password recovery)
gh share post spec.md --title "Partner Review" --password "temp-pass"

# Keep the password out of shell history
GH_SHARE_PASSWORD="temp-pass" gh share post spec.md --title "Partner Review"

# Multi-file page: pass a directory (index.html with local css/js inlined), wait until live
gh share post ./prototype --type raw --title "Prototype" --password "temp-pass" --wait

# Private media (encrypted as .enc blob, decrypted in browser via Blob URL)
gh share post diagram.png --type media --title "Architecture" --private

# Convert a private share to public (decrypts content and media)
gh share update 2026-12-14-internal-notes --public

# Rotate your master password across all private shares (existing #k= links stay valid)
gh share private rotate-master
```

> Note: Existing `gh share list`, `open`, `edit`, `append`, and `update` automatically unwrap private shares using your local `MasterKey` (no `keys.json` needed). Converting an already-public share to `--private` is blocked because old plaintext remains in public Git history.

### 5. Manage and update your shares

```bash
# List all published shares
gh share list

# Output as JSON
gh share list --json

# Open a share in your default browser
gh share open 2026-11-04-worker-pool-pattern

# Update content or metadata of an existing share (preserves untouched metadata)
gh share update 2026-11-04-worker-pool-pattern new_worker.go
gh share update 2026-11-04-worker-pool-pattern --title "New Title" --theme dark

# Append content to an existing share
gh share append 2026-11-04-worker-pool-pattern translation.md
gh share append 2026-11-04-worker-pool-pattern "## Benchmark Results\n..."

# Open a share in your text editor ($VISUAL or $EDITOR) and auto-push on save
gh share edit 2026-11-04-worker-pool-pattern

# Rename a share (leaves an HTML redirect at the old path by default)
gh share mv 2026-11-05-old-slug 2026-11-05-new-slug
gh share mv 2026-11-05-old-slug 2026-11-05-new-slug --no-redirect

# Remove a share
gh share rm 2026-11-04-worker-pool-pattern
```

## Conventions

- Default target repository: `<gh-username>/share` (can be overridden with `-R <owner>/<repo>` or `GH_SHARE_REPO`).
- Output URL structure: `https://<owner>.github.io/share/s/<slug>/`.
- Slug format: `YYYY-MM-DD-<english-kebab>` (ASCII only — no Chinese in the path).
- Renames via `gh share mv` leave an HTML redirect stub at the old path (GitHub Pages cannot emit HTTP 301/302).
- Built-in themes: `paper` (serif), `dark`, `terminal` (monospace green), or default (auto light/dark).

## License

MIT
