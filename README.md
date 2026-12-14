# 🔐 LocalPass

**English** · [简体中文](README.zh-CN.md)

A local-first, cross-platform password manager with its own browser autofill extension.

Every credential is encrypted with **Argon2id (128 MiB) + AES-256-GCM** and stays on your machine. The cloud only ever holds ciphertext, and your master password is never uploaded.

![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)
![Wails](https://img.shields.io/badge/Wails-v2.13-f94877)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=white)
![TypeScript](https://img.shields.io/badge/TypeScript-5.6-3178C6?logo=typescript&logoColor=white)
![Vite](https://img.shields.io/badge/Vite-7-646CFF?logo=vite&logoColor=white)
![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows-lightgrey)
[![ci](https://github.com/LeeMoon-glow/localpass/actions/workflows/ci.yml/badge.svg)](https://github.com/LeeMoon-glow/localpass/actions/workflows/ci.yml)
[![release](https://github.com/LeeMoon-glow/localpass/actions/workflows/release.yml/badge.svg)](https://github.com/LeeMoon-glow/localpass/actions/workflows/release.yml)

Version: **2.3.0**

---

## 📸 Screenshots

**Unlock** — master password, Touch ID or recovery code; decryption only ever happens locally

![Unlock screen](docs/screenshots/unlock.png)

**Main window** — category navigation on the left, item list in the middle, details on the right: login data, TOTP with countdown, security assessment, version history, notes and same-site duplicate warnings

![Main window](docs/screenshots/main.png)

**Editor** — a slide-over drawer that switches by type (login / passkey / secure note / card), with a live strength meter and TOTP QR preview

![Editor](docs/screenshots/edit.png)

**Security checkup** — counts and score for weak passwords, reuse and missing 2FA; click through to the item

![Security checkup](docs/screenshots/health.png)

**Browser extension** — the pairing token is shown masked only, and the extension reads passwords over a loopback port; extract, load and diagnose steps are right there

![Browser extension](docs/screenshots/extension.png)

**Settings** — vault location and size, background service status and request count, stay-in-background, launch at login, master password and recovery code

![Settings](docs/screenshots/settings.png)

---

## ✨ Features

**Security & encryption**

- Envelope encryption (format `hv=2`): the master password only wraps a random DEK, so changing it never rewrites the vault; recovery codes supported
- Two ways to unlock: master password / Touch ID (macOS LocalAuthentication)
- Auto-lock, clipboard clearing on a timer, vault relocation, audit log (last 1000 entries)
- Vault file permissions `0600`, containing directory `0700`

**Password management**

- Create, edit, delete, favorite, tag; version history with rollback; secure notes; credit cards
- Trash: soft delete, restore, permanent delete (with tombstones so an old cloud copy cannot resurrect an item)
- TOTP 2FA: 6-digit codes, QR image import
- Passkey: software WebAuthn (ECDSA P-256, attestation `none`) for site registration and sign-in

**Browser extension (Manifest V3)**

- Autofill (including forms inside iframes), confirmation before saving, per-account dedupe
- Save dialog docks to the top-right, auto-dismisses after a **10-second countdown**, stacks in order; it neither dims nor blocks the page
- Nothing is lost if you ignore it: the toolbar badge shows a green `1`, and “Save to LocalPass” in the popup writes the pending credential
- Passkey interception with three dialogs (create / use / hand off to the system), each with matching button labels
- Encrypted offline queue (staged while the desktop app is locked or closed, flushed once a minute)
- Built-in diagnostics: one panel reports whether the content script is injected, password-field counts per frame, capture/pending state, desktop connectivity and how many items exist for the site

**Sync & migration**

- WebDAV multi-device “pull → merge → push”, timestamp + tombstone conflict resolution, duplicate IDs converge automatically
- Import: CSV from Chrome / Edge / Firefox / Bitwarden / 1Password, plus encrypted ZIP / 7z archives
- Export: standard CSV; the desktop app can extract the extension and open its folder in one click

**Updates**

- Checks GitHub Releases in the background (once, ~8 s after launch) and tells you when a newer version exists: in-app toast, a dot on the Settings entry, and a macOS/Windows system notification
- Settings → Software update shows current/latest version, release date and the release notes; “Download & install” fetches the installer for your platform, verifies it against the release’s `SHA256SUMS`, then opens it — installation itself stays in your hands
- Only `api.github.com` is contacted; no device ID, no telemetry. Set `LOCALPASS_NO_UPDATE_CHECK=1` to turn it off entirely

**Run modes**

- App mode / **background service mode** (no window, no WebView, about 40 MB resident)
- Stay in background on close (macOS Dock / Windows taskbar); the menu and Settings can both quit for real
- System tray: a menu-bar / notification-area entry with “Show window / Lock vault / Quit”, reusing the app icon
- Launch at login (macOS LaunchAgent / Windows startup), periodic sync

---

## 🛠 Tech stack

| Layer | Technology |
|---|---|
| Desktop shell | [Wails v2.13](https://wails.io) (Go 1.25 + system WebView) |
| Backend | Go: Argon2id, AES-GCM, gowebdav, go-keyring, cbor, zip/7z |
| Frontend | React 19 + TypeScript + Vite 7 |
| Extension | Manifest V3 (plain JS + Shadow DOM) |

---

## 🚀 Getting started

Requirements: Go ≥ 1.25, Node.js ≥ 20 and the [Wails CLI](https://wails.io/docs/gettingstarted/installation).

```bash
# 1. Frontend dependencies
cd frontend && npm install && cd ..

# 2. Development (frontend hot reload; also generates the frontend/wailsjs bindings)
wails dev

# 3. Production build → build/bin/ (macOS produces localpass.app)
wails build
```

> `frontend/wailsjs/` holds Wails-generated bindings and is git-ignored. After a fresh clone run `wails dev` / `wails build` (or just `wails generate module`) once, otherwise a bare `npm run build` fails on missing type definitions.

```bash
# Package the browser extension → dist/LocalPass-Extension-<ver>.zip (structure-checked + sha256)
./scripts/package-extension.sh

# Package installers → dist/
./scripts/package-macos.sh                 # universal + dmg (supports --sign / --notarize)
./scripts/package-windows.sh               # NSIS installer (needs mingw-w64 + makensis)
./scripts/package-windows.ps1              # build natively on Windows (recommended)
./scripts/package-linux.sh                 # build + deb inside an ubuntu 22.04 container

# Version consistency check (main.go ↔ extension manifest ↔ tag)
./scripts/check-version.sh v2.3.0
```

Signing, notarization and CI details live in [docs/PACKAGING.md](docs/PACKAGING.md). There are two pipelines: `ci.yml` checks formatting, tests, version consistency and build smoke tests on `main` and pull requests; `release.yml` runs on a tag and produces installers for the three platforms plus the extension zip and `SHA256SUMS`, then creates the Release and attaches the assets (`git tag v2.3.0 && git push origin v2.3.0`).

---

## 📖 Usage

### First run

1. Start the app → choose a strong master password (**there is no recovery mechanism**, so remember it; saving a recovery code is recommended)
2. Unlock with the master password, or enable Touch ID in Settings
3. Import old data: pick a CSV or a ZIP / 7z archive on the Import page
4. Configure sync (optional): enter WebDAV details on Cloud sync (Jianguoyun needs an **app password**; the login password always returns 401)

### Pairing the browser extension

1. Desktop app → Browser extension → **Extract and open extension folder** (overwrites `~/Downloads/LocalPass-Extension`)
2. `chrome://extensions` → enable “Developer mode” → “Load unpacked” → pick that folder
3. Back in the app, click **Copy to clipboard** (the full token only leaves through here; the UI shows `first4…last4`)
4. Open the extension popup → paste the token → save
5. Make sure the version on the `chrome://extensions` card matches the desktop app (currently `2.3.0`); if not, you loaded an old copy — reload it or remove the extra copy

> The clipboard is cleared 60 seconds later (only if it still holds the token). Regenerating the token invalidates the old one immediately and the extension must be re-paired.

### Running in the background

```bash
# Everyday use: Settings → Background service → “Switch to service mode”; the window closes, no terminal needed
LocalPass --service                 # run windowless; the extension keeps working
LocalPass --service --ask-password  # prompt for the password when the keychain has none
LocalPass --status                  # running state / locked or not / request count
LocalPass --stop                    # graceful shutdown
LocalPass --help                    # every flag
```

| Flag | Meaning |
|---|---|
| `--service, -s` | Background service mode: only the local API used by the extension |
| `--addr 127.0.0.1:4848` | Listen address (the extension is hard-wired to 4848; changing the port requires changing it too) |
| `--keyring` / `--no-keyring` | Prefer unlocking through the system keychain (on by default) |
| `--ask-password` | Force an interactive master-password prompt (no echo) |
| `--password-stdin` | Read the master password from stdin, for scripts / LaunchAgent |
| `--remember` | Write the key to the system keychain after unlocking, for password-free starts |
| `--sync-every 15m` | Periodic sync interval; `0` disables it (default 15m) |
| `--idle-lock 30m` | Clear the in-memory key after this idle period; `0` never clears (default 0) |
| `--log <path>` | Log file; `-` writes to stderr |

Logs: `~/.localpass/service.log`. See [docs/PROJECT.md](docs/PROJECT.md) for the full architecture and API reference.

### What the extension does on a page

| Situation | Behaviour |
|---|---|
| Focusing a login field | Account suggestions appear on the right (the desktop app must be unlocked); picking one verifies via Touch ID / system password before filling |
| Submitting a login form | A “Save password?” card appears top-right with a **10-second countdown**; when it hits zero the card collapses but the pending credential is kept and the badge stays `1` |
| Ignoring or closing the card | Toolbar icon → “Save to LocalPass” (falls back to the pending credential); you can also run “Why wasn't this saved?” diagnostics |
| Passkey sign-in | “Use a passkey to sign in” with “Cancel / Use this key” buttons (“Cancel / Hand to system” when none exists) |
| Desktop app not running | Saves go to the encrypted offline queue and are written automatically once it is back; the popup shows how many are waiting |

---

## 📁 Project layout

```
├── main.go                 # Entry: CLI parsing, window, service-mode dispatch
├── app.go                  # All Go methods exposed to the frontend (Wails Bind)
├── service.go              # Service mode: local HTTP API wiring
├── service_switch.go       # Switching between app mode and background service
├── updater_app.go          # Update check / installer download (Wails-bound entry points)
├── internal/               # Self-contained subsystems, kept out of package main
│   ├── autostart/          #   Launch at login (LaunchAgent / registry / XDG)
│   ├── svcproc/            #   Service process: probe, terminate, spawn (unix + windows)
│   ├── tray/               #   System tray (icon + menu) behind a 3-method Host interface
│   └── uiwatchdog/         #   WebKit hang detection (ui-hang.log + restart)
├── core/                   # Core: crypto, storage, merge, audit, TOTP, Passkey, local API
│   ├── crypto.go           #   Argon2id + AES-256-GCM
│   ├── envelope.go         #   Envelope encryption (hv=2)
│   ├── storage.go store.go #   Vault I/O, item CRUD
│   ├── merge.go dedupe.go  #   Multi-device merge, duplicate ID convergence
│   ├── purge.go migrate.go #   Permanent-delete markers, legacy migration
│   ├── server.go           #   Local API (origin allowlist + pairing token)
│   ├── audit.go            #   Audit log
│   └── totp.go passkey.go  #   TOTP / WebAuthn
├── sync/                   # Sync providers (WebDAV implemented, OneDrive placeholder)
├── browser-extension/      # Manifest V3 extension (background / content_script / popup / icons)
├── frontend/               # React 19 + TS + Vite (components/ holds the views and dialogs)
├── build/                  # Wails build assets and icons (appicon.png, icon.ico)
├── scripts/                # Three-platform packaging, extension packaging, version checks
├── docs/                   # PROJECT / PACKAGING / screenshots
└── .github/workflows/      # ci.yml (PR checks) + release.yml (tag → build → release)
```

Test files in the repo root are grouped by theme: `app_test.go` (App-level units), `vault_flow_test.go` (envelope / KDF / tombstones), `sync_flow_test.go` (WebDAV sync), `service_flow_test.go` (CLI, service switching, local API).

---

## 🔐 Data and security model

Everything local lives in `~/.localpass/`:

| File | Contents |
|---|---|
| `vault.dat` | Encrypted vault (items, trash, version history, purge markers) |
| `config.json` | Settings and the extension pairing token (`0600`) |
| `audit.json` | Audit log (last 1000 entries) |
| `service.log` | Service-mode log |
| `ui-hang.log` | UI hang records (only created when triggered) |

- Backing up is just copying `vault.dat`; **lose the master password or recovery code and the vault cannot be opened** — there is no back door
- The local API binds to `127.0.0.1` and has three gates: `Origin` must be `chrome-extension://` / `moz-extension://`; everything except `/api/status` must carry `X-LocalPass-Token` (constant-time comparison; requests are rejected when no token is configured); and all credentials travel inside an **application-layer encrypted channel** (HKDF-SHA256 from the pairing token, AES-256-GCM per message, nonce + timestamp replay protection) — a local packet capture only sees ciphertext
- Rejected requests are recorded with source address and port, `Origin`, `User-Agent`, method/path and token state; bursts are coalesced into one alert that shows in the app (banner + toast) and as a system notification.
- The token is stored in plaintext in `config.json` and is readable by other processes running as the same user; loopback traffic is plain HTTP. That is the inherent boundary of “same machine, same user”

---

## 🧪 Tests

```bash
go test ./core/... .         # crypto / migration / merge / audit / local-API access / watchdog…
go test -race ./core/... .   # race detector
go vet ./core/... .          # static checks
cd frontend && npm run build # tsc type check + vite build
```

---

## ⚠️ Known limitations

- OneDrive sync is still a placeholder — use WebDAV
- Passkeys are software-simulated (attestation `none`), not hardware keys
- The tray icon is icon + three menu entries (show window / lock / quit) with no live status text; with “stay in background” off, closing the window quits
- Automatic unlock in service mode relies on the keychain already holding the key (unlock once in the UI with “remember” enabled)
- Vault format `hv=2`: after upgrading, **older clients cannot read it** — upgrade every device together
- Updates are never installed silently: the verified installer is downloaded and opened, and you finish the install (macOS drag to Applications / Windows NSIS / Linux `dpkg -i`)
- Non-standard login buttons on LAN admin panels (e.g. routers) are covered for `div` / `img` shapes; if saving still fails, use “Diagnose this page” in the popup
- If a new device already had its own vault, it is a different vault from the one in the cloud: go to Cloud sync → Connect cloud vault and enter the cloud vault’s master password or recovery code to merge them

---

## 🌐 Interface language

The desktop UI ships in Chinese and English. It follows the system language on first launch and can be switched in Settings → About (or from the unlock screen); the choice is remembered.

---

## 📚 Documentation

- [docs/PROJECT.md](docs/PROJECT.md) — architecture diagrams, API reference, full guide (Chinese)
- [docs/PACKAGING.md](docs/PACKAGING.md) — packaging, signing and notarization for the three platforms (Chinese)

## 📄 License

Internal project, no open-source license specified.
