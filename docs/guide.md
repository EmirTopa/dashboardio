# Dashboardio guide

[← Back to Dashboardio](../README.md) · [Settings](#configure) · [Privacy](#privacy-and-credentials) · [Build](#build-from-source) · [Troubleshooting](#troubleshooting)

## Installation and updates

1. Download `Dashboardio-Setup.exe` from [Releases](https://github.com/EmirTopa/dashboardio/releases/latest). For older ZIP-only releases, follow the installation instructions for that tag. [Version 1.0.1](https://github.com/EmirTopa/dashboardio/tree/v1.0.1#install) requires Node.js and WebView2.
2. Run Setup as your own Windows user. Choose whether to start at sign-in and, on first install, whether to configure LibreHardwareMonitor. Windows may warn about an unknown publisher because the installer has no Authenticode signature.
3. Launch Dashboardio. The app lives in `%LOCALAPPDATA%\Programs\PcDashboard`. Your settings and layout live separately in `%LOCALAPPDATA%\PcDashboard`.

**Upgrading from the old ZIP** — Exit the old dashboard from the tray and run Setup once. Existing configuration and layout are retained.

**Updates** — Installed release builds check GitHub for a signed update at startup and every six hours. Select **Update available** in the header or tray menu, then **Update now**, **Release notes**, or **Later**. Later hides the header notice until the next successful check. Use **Check for updates** in the menu for a manual check. Downloads start only after confirmation. The app verifies the release signature and installer checksum, then runs Setup and restarts. Automatic updates leave hardware setup and sign-in preferences alone. Preview, server-only, and development builds skip these checks.

## LibreHardwareMonitor

Without LibreHardwareMonitor, Dashboardio can still show CPU load and memory use. It can also read NVIDIA GPU stats through `nvidia-smi`.

The dashboard reads CPU temperature and power from [LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor) (LHM). The regular installer can set up a per-user Winget copy and start it minimized with your current permissions. For versions that support loopback, the web server binds to `127.0.0.1:8085`. Through v0.9.6, LHM can substitute an all-interface listener for that address, so setup disables its web server by default. Dashboard sensors are unavailable until you configure a supported LHM build or set `LHM_URL` to an endpoint you manage. [Upstream loopback fix](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/pull/2579)

From the installation folder, preview the helper’s changes with a dry run.

```powershell
powershell -ExecutionPolicy Bypass -File .\lhm.ps1 -DryRun
```

Use `-AllowLhmLan` with `install.ps1` or `-AllowLan` with `lhm.ps1` only when you intend to expose LHM on all interfaces. LHM v0.9.6 accepts fan and sensor changes from web pages or network clients that can reach it. Restrict network access before exposing the listener. Winget upgrades can replace the per-user LHM settings, so rerun the setup after upgrading. [Upstream sensor-control fix](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/commit/4c64fb50)

For **elevated startup**, first exit any existing LHM instance. Install [PawnIO](https://github.com/namazso/PawnIO.Setup/releases) separately if you need its sensors. As an administrator, place the complete official LHM release in a dedicated directory under Program Files and place `lhm.ps1` from a trusted Dashboardio release in its own protected Program Files directory. Use administrator-owned directories and files, with write permissions limited to Administrators, SYSTEM, and TrustedInstaller. Remove any inheritable write permissions for other principals in the LHM tree. Run the protected helper from an administrator PowerShell for the account that should start LHM:

```powershell
& 'C:\Program Files\Dashboardio Setup\lhm.ps1' -TrustedExe 'C:\Program Files\LibreHardwareMonitor\LibreHardwareMonitor.exe'
```

The `lhm.ps1` helper attempts to remove legacy Dashboardio startup tasks when you run it. If Windows denies that removal, delete the dashboard-managed `LibreHardwareMonitor` task in Task Scheduler as an administrator and exit the old instance. Separately managed LHM tasks and running copies require manual review, including verification of their current listener. To remove the new protected task, run the Program Files copy of `lhm.ps1` with `-Uninstall` from an administrator shell.

## Layout and controls

- Open **⋯** or the tray menu to choose **Monitor**, **Edge**, and **Size**. Choose **Exit** to release the reserved space.
- Select **Edit layout** to drag cards into a new order, hide a card, or click individual readings to toggle them. Select **Done** when finished.
- Open <http://127.0.0.1:8787> to see the browser view. Both views share `%LOCALAPPDATA%\PcDashboard\layout.json`.

![Claude Code and Codex usage cards in the browser dashboard](images/ai-usage.png)

- **Sensor names:** the Cooling card shows LibreHardwareMonitor's sensor names. Many boards only report `Fan #2` or `Temperature #1`; rename them in LHM (right-click a sensor → **Rename**, e.g. `Pump` or `VRM`) and the dashboard picks up the new name. Click a row in edit mode to hide sensors you don't need.
- **Uninstall** via Windows Settings → Apps → Installed apps → Dashboardio. This keeps your personal settings and LibreHardwareMonitor. For a ZIP-only install, run the included `uninstall.ps1` as a regular user. Its optional `-RemoveSettings` and `-RemoveLhm` switches apply only to script-managed installs.

## Configure

The settings file is `%LOCALAPPDATA%\PcDashboard\config.json`. It is created on first run; open it from the tray. Restart the app after editing it.

| Key | Default | Meaning |
|---|---|---|
| `Edge` | `left` | `left`, `right`, `top`, `bottom` |
| `Size` | `1/3` | share of the monitor: `1/4`, `1/3`, `1/2`, `2/3`, or `1/1` (fills the monitor as a normal window, not reserved). Width for left/right, height for top/bottom |
| `Width` | `640` | fixed strip size in physical pixels, used only when `Size` is `""` |
| `Monitor` | `""` | e.g. `\\.\DISPLAY2`; empty = first non-primary monitor, or the only one |
| `StartServer` | `true` | reuse a dashboard API on `ServerPort`, or start the built-in service on the configured address |
| `NodePath` | `""` | optional Node executable for a custom JavaScript server |
| `ServerScript` | `""` | optional custom Node server script. Empty uses the native service by default |
| `ServerPort` | `8787` | if you change it, change the port in `Url` too |
| `Url` | `http://127.0.0.1:8787/?embed=1` | dashboard URL used for the stats and layout API. Other page paths open in the default browser |

Server environment variables. `PORT` applies to standalone server mode. The desktop app uses `ServerPort`.

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8787` | HTTP port |
| `HOST` | `127.0.0.1` | set `0.0.0.0` to view from another device using the dashboard PC's IP address (exposes session titles and folder names; open the port in your firewall yourself) |
| `ALLOWED_HOSTS` | empty | comma-separated additional hostnames or IP addresses without ports for a LAN listener, such as `dashboard-pc,dashboard-pc.lan` |
| `LHM_URL` | `http://127.0.0.1:8085/data.json` | LibreHardwareMonitor endpoint |
| `NIC` | `""` | regex on the network adapter name to show, e.g. `Wi-Fi`; empty = the adapter that moved the most data |
| `LAYOUT_FILE` | `%LOCALAPPDATA%\PcDashboard\layout.json` | where the card layout is saved |
| `CLAUDE_USER_AGENT` | `claude-code/2.1.34` | User-Agent for the Claude usage request |

## Privacy and credentials

Dashboardio reads existing local credentials and session logs. The desktop updater also contacts GitHub to check for releases.

- **Claude Code limits:** the server reads your existing Claude Code login from `~/.claude/.credentials.json`.
  - It sends that token only to `api.anthropic.com/api/oauth/usage`.
  - It never refreshes, stores, logs, or returns the token to the browser.
  - If the login is expired, the dashboard shows "login stale". Run `claude` once to refresh it.
- **Token totals and sessions:** read from `~/.claude/projects/**.jsonl` and `~/.codex/sessions/**.jsonl`.
  - Only numbers, session titles, folder names, and states are returned.
  - Message text is never returned.
- **Bind address:** the server binds to `127.0.0.1` by default.

> **Note:** the Claude usage endpoint is **unofficial and undocumented**. It may change or break at any time. Everything else keeps working if it does.

## Build from source

Requires [Go 1.24 or newer](https://go.dev/dl/) for Windows x64.

1. Clone and build:
   ```powershell
   git clone https://github.com/EmirTopa/dashboardio.git
   cd dashboardio
   .\scripts\build.ps1
   ```
   The output goes to `dist\PcDashboard`. Run `.\dist\PcDashboard\PcDashboard.exe --preview` to review the strip in a separate window alongside the installed copy. The preview uses an ephemeral port and shares the card layout. To change where the preview is pinned, choose **⋯ → Monitor** and **Edge**. The preview stays on top and releases the reserved space when it closes.
2. For a script-managed installation, run the following command. If you already installed Dashboardio using Setup, use the [installer build](#releases) instead.
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\dist\PcDashboard\install.ps1
   ```

UI-only development, without the app:
```powershell
.\dist\PcDashboard\PcDashboard.exe --serve
```
Then open <http://127.0.0.1:8787>. The page reloads itself when `index.html` changes.

### Releases

To build a local installer, install Inno Setup 6 and run `.\scripts\setup.ps1 -Version v0.0.0`. The output is `dist\Dashboardio-Setup.exe`. Run `.\tests\installer.ps1` for an isolated install, upgrade and uninstall test.

After the release changes have landed, push a new stable version tag on the reviewed commit. For example:

```powershell
git tag v1.1.0
git push origin v1.1.0
```

The workflow tests and builds the tagged source, verifies the downloaded build artifacts, then publishes `Dashboardio-Setup.exe`, `dashboardio-update.json`, and the legacy `PcDashboard-win-x64.zip`. Use increasing `vMAJOR.MINOR.PATCH` tags with components between 0 and 65535. The updater follows the latest GitHub release and rejects downgrades.

The tag job signs the installer name, version and SHA-256 digest with Ed25519. The Actions secret `DASHBOARDIO_UPDATE_SEED` must contain the base64 encoding of the 32-byte seed corresponding to `native/internal/release/public.key`. A missing or mismatched key stops publication. Keep a secure backup and restrict who can change workflows or push release tags. To check the public key with the seed already in the environment, run `go -C native run ./cmd/signrelease public`. Replacing the public key without a migration prevents older installs from trusting future releases.

## Troubleshooting

- **Custom server script fails to start:** verify the configured script path and Node installation, then choose **Reload** from the tray.
- **No temperatures ("temps off"):** follow the LibreHardwareMonitor setup above, then check that <http://127.0.0.1:8085/data.json> opens.
- **Space stays reserved after a crash:** start the app and exit it from the tray, or sign out and back in.
- **Errors:** see `%LOCALAPPDATA%\PcDashboard\error.log`.

[Back to Dashboardio](../README.md)
