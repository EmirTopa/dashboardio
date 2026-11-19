# PC Dashboard

A live PC stats and AI-usage strip for Windows. It docks to one edge of a monitor and reserves that space like the taskbar does, so maximized windows stay out of it.

It shows:
- **Hardware:** CPU, GPU, RAM, and drives (load, temperatures, power, clocks, disk read/write).
- **Network:** download and upload speed of your main adapter.
- **Cooling:** motherboard and AIO fan/pump RPM, motherboard temperatures.
- **Claude Code:** 5-hour and weekly limits, token totals, active sessions.
- **Codex:** 5-hour and weekly limits, token totals, active sessions.

It has two parts:
- **`server/`:** a dependency-free Node.js server (`/api/stats` plus a single-file web UI) on `http://127.0.0.1:8787`.
- **`src/PcDashboard/`:** a small .NET WinForms app. It docks a WebView2 strip, starts the server for you, and lives in the tray.

## Install

### 1. Prerequisites

| What | Why | How |
|---|---|---|
| Windows 10/11 x64 | — | — |
| [Node.js](https://nodejs.org) LTS | runs the stats server | `winget install OpenJS.NodeJS.LTS` |
| WebView2 Runtime | renders the strip (preinstalled on Windows 11) | `winget install Microsoft.EdgeWebView2Runtime` |
| [LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor) (LHM) | temperatures, power, clocks | installed by `install.ps1` (step 3) |

Without LHM you still get CPU load, RAM, and NVIDIA GPU stats (via `nvidia-smi`); the strip then shows "temps off".

### 2. Install the app

1. Download `PcDashboard-win-x64.zip` from [Releases](../../releases) and extract it.
2. In the extracted folder, run:
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\install.ps1
   ```

The script:
- Installs to `%LOCALAPPDATA%\Programs\PcDashboard`. No admin needed.
- Adds a Startup shortcut. Pass `-NoAutostart` to skip it.
- Installs and configures LibreHardwareMonitor (step 3). Pass `-NoLhm` to skip it.
- Starts the app.

Re-running it is safe: it only fixes what is missing.

The release is self-contained, so you don't need to install .NET.

### 3. LibreHardwareMonitor

CPU temperature and power need a kernel driver, so the dashboard reads them from [LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor) (MPL-2.0). `install.ps1` sets it up for you:

1. Uses LHM if it's already installed (running, in its startup task, or from winget). Otherwise runs `winget install LibreHardwareMonitor.LibreHardwareMonitor` (portable, per user, no admin).
2. Turns on its web server on port 8085 and makes it start minimized to the tray. Other LHM settings are kept.
3. Asks for admin rights **once** (UAC), only if something is missing, to:
   - install the [PawnIO](https://github.com/namazso/PawnIO.Setup) driver LHM uses (`namazso.PawnIO`),
   - add the `LibreHardwareMonitor` scheduled task, which starts LHM elevated at sign-in. It's the same task LHM's own **Run On Windows Startup** creates.
4. Starts LHM and checks `http://127.0.0.1:8085/data.json`.

To see what it would do without changing anything:
```powershell
powershell -ExecutionPolicy Bypass -File .\lhm.ps1 -DryRun
```

> **Security notes**
> - LHM's web server listens on your network, not only on localhost, and has no password, so other devices can read your sensors at `http://<this-pc>:8085`. To keep them out, block inbound TCP 8085 in Windows Firewall (the dashboard uses 127.0.0.1, which the firewall doesn't filter), for example from an admin PowerShell:
>   ```powershell
>   New-NetFirewallRule -DisplayName 'Block LibreHardwareMonitor 8085' -Direction Inbound -Protocol TCP -LocalPort 8085 -Action Block
>   ```
> - LHM 0.9.6's web server accepts fan and sensor changes from any page open in your browser, and from other devices on your network. It's [fixed in LHM's code](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/commit/4c64fb50) but not released yet; update LHM (`winget upgrade LibreHardwareMonitor.LibreHardwareMonitor`) once a newer release is out, or install with `-NoLhm` if that's a concern.
> - `winget upgrade` replaces LHM's folder, including its settings. Re-run `install.ps1` afterwards.

**Manual setup** (with `-NoLhm`): run `LibreHardwareMonitor.exe` as administrator, turn on **Options → Remote Web Server → Run** (port **8085**), and **Options → Run On Windows Startup**.

## Use

- **Edit layout:** click the ⚙ next to the host name, or use **Edit layout** in the tray menu.
  - Drag a card by its ⠿ handle to reorder.
  - Click any stat to hide or show it. **Hide card** removes a whole card, and the other cards widen to fill the space.
  - In the desktop strip, also pick **Size** (1/4, 1/3, 1/2 or 2/3 of the monitor, or Full), **Edge** (left, right, top, bottom) and, with several monitors, **Screen** (Auto or a display number).
  - The layout is saved to `%LOCALAPPDATA%\PcDashboard\layout.json` and shared between the strip and any browser view.
- **Tray icon:** Reload, Edit layout, Size, Monitor, Open settings file, and Exit. Exit frees the reserved space.
- **Sensor names:** the Cooling card shows LibreHardwareMonitor's sensor names. Many boards only report `Fan #2` or `Temperature #1`; rename them in LHM (right-click a sensor → **Rename**, e.g. `Pump` or `VRM`) and the dashboard picks up the new name. Click a row in edit mode to hide sensors you don't need.
- **Browser:** the same dashboard is at <http://127.0.0.1:8787>.
- **Uninstall:**
  ```powershell
  powershell -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\Programs\PcDashboard\uninstall.ps1"
  ```
  Add `-RemoveSettings` to also delete the settings. LibreHardwareMonitor stays installed; the uninstaller removes only the startup task it added (one UAC prompt). Add `-RemoveLhm` to also uninstall LHM (if winget installed it); the PawnIO driver stays, since other tools use it.

## Configure

The settings file is `%LOCALAPPDATA%\PcDashboard\config.json`. It is created on first run; open it from the tray. Restart the app after editing it.

| Key | Default | Meaning |
|---|---|---|
| `Edge` | `left` | `left`, `right`, `top`, `bottom` |
| `Size` | `1/3` | share of the monitor: `1/4`, `1/3`, `1/2`, `2/3`, or `1/1` (fills the monitor as a normal window, not reserved). Width for left/right, height for top/bottom |
| `Width` | `640` | fixed strip size in physical pixels, used only when `Size` is `""` |
| `Monitor` | `""` | e.g. `\\.\DISPLAY2`; empty = first non-primary monitor, or the only one |
| `StartServer` | `true` | start the bundled server if nothing is listening on `ServerPort` |
| `NodePath` | `""` | empty = find `node.exe` on PATH |
| `ServerScript` | `""` | empty = `server\server.js` next to the exe |
| `ServerPort` | `8787` | if you change it, change the port in `Url` too |
| `Url` | `http://127.0.0.1:8787/?embed=1` | page shown in the strip |

Server environment variables, for running `server.js` yourself:

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8787` | HTTP port |
| `HOST` | `127.0.0.1` | set `0.0.0.0` to view from another device on your LAN (exposes session titles and folder names; open the port in your firewall yourself) |
| `LHM_URL` | `http://127.0.0.1:8085/data.json` | LibreHardwareMonitor endpoint |
| `NIC` | `""` | regex on the network adapter name to show, e.g. `Wi-Fi`; empty = the adapter that moved the most data |
| `LAYOUT_FILE` | `%LOCALAPPDATA%\PcDashboard\layout.json` | where the card layout is saved |
| `CLAUDE_USER_AGENT` | `claude-code/2.1.34` | User-Agent for the Claude usage request |

## Privacy and credentials

**No credentials are stored in this repo or in the app's settings.** Everything is read locally at runtime from your own machine:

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

Requires the [.NET 8 SDK](https://dotnet.microsoft.com/download) or newer (`winget install Microsoft.DotNet.SDK.8`).

1. Clone and build:
   ```powershell
   git clone https://github.com/EmirTopa/dashboardio.git
   cd dashboardio
   .\scripts\build.ps1
   ```
   The output goes to `dist\PcDashboard`. Pass `-FrameworkDependent` for a small build that needs the .NET 8 Desktop Runtime.
2. Install the build:
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\dist\PcDashboard\install.ps1
   ```

UI-only development, without the app:
```powershell
node server\server.js
```
Then open <http://127.0.0.1:8787>. The page reloads itself when `index.html` changes.

### Releases

The GitHub Actions workflow builds the app on every push. To publish a release:
```powershell
git tag v1.0.0
git push origin v1.0.0
```
The workflow then attaches `PcDashboard-win-x64.zip` to a GitHub Release. It uses only the built-in `GITHUB_TOKEN`; no secrets need to be configured.

## Troubleshooting

- **Strip shows "Node.js was not found":** install Node, then choose **Reload** from the tray.
- **No temperatures ("temps off"):** re-run `install.ps1`; it starts LibreHardwareMonitor and fixes its settings. Check that LHM's tray icon is there and that <http://127.0.0.1:8085/data.json> opens.
- **Space stays reserved after a crash:** start the app and exit it from the tray, or sign out and back in.
- **Errors:** see `%LOCALAPPDATA%\PcDashboard\error.log`.

## License

[MIT](LICENSE)
