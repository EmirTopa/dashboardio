# PC Dashboard

A live PC stats and AI-usage strip for Windows. It docks to one edge of a monitor and reserves that space like the taskbar does, so maximized windows stay out of it.

![CPU, GPU, memory and network cards docked along the left edge beside a maximized window showing the dashboard's source code](docs/images/docked-dashboard.png)

[Download for Windows](../../releases) · [Installation guide](#install)

## What it shows

- **Hardware:** CPU, GPU, RAM, and drives (load, temperatures, power, clocks, disk read/write).
- **Network:** download and upload speed of your main adapter.
- **Cooling:** motherboard and AIO fan/pump RPM, motherboard temperatures.
- **Claude Code:** 5-hour and weekly limits, token totals, active sessions.
- **Codex:** detected plan, reported quota windows, local token totals, active sessions.
- **Rules:** start an app when another one starts (e.g. Blitz with League of Legends) and close it again afterwards.

![Claude Code and Codex cards showing quota usage, reset times and token totals](docs/images/ai-usage.png)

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
2. In a non-administrator PowerShell window, run this from the extracted folder:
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

The dashboard reads CPU temperature and power from [LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor) (LHM). The regular installer can set up a per-user Winget copy and start it minimized with your current permissions. For versions that support loopback, the web server binds to `127.0.0.1:8085`. Through v0.9.6, LHM can substitute an all-interface listener for that address, so setup disables its web server by default. Dashboard sensors are unavailable until you configure a supported LHM build or set `LHM_URL` to an endpoint you manage. [Upstream loopback fix](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/pull/2579)

To see what it would do without changing anything:
```powershell
powershell -ExecutionPolicy Bypass -File .\lhm.ps1 -DryRun
```

Use `-AllowLhmLan` with `install.ps1` or `-AllowLan` with `lhm.ps1` only when you intend to expose LHM on all interfaces. LHM v0.9.6 accepts fan and sensor changes from web pages or network clients that can reach it. Restrict network access before exposing the listener. Winget upgrades can replace the per-user LHM settings, so rerun the setup after upgrading. [Upstream sensor-control fix](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/commit/4c64fb50)

For **elevated startup**, first exit any existing LHM instance. Install [PawnIO](https://github.com/namazso/PawnIO.Setup/releases) separately if you need its sensors. As an administrator, place the complete official LHM release in a dedicated directory under Program Files and place `lhm.ps1` from a trusted Dashboardio release in its own protected Program Files directory. Use administrator-owned directories and files, with write permissions limited to Administrators, SYSTEM, and TrustedInstaller. Remove any inheritable write permissions for other principals in the LHM tree. Run the protected helper from an administrator PowerShell for the account that should start LHM:

```powershell
& 'C:\Program Files\Dashboardio Setup\lhm.ps1' -TrustedExe 'C:\Program Files\LibreHardwareMonitor\LibreHardwareMonitor.exe'
```

When upgrading, the regular installer attempts to remove a legacy Dashboardio-created startup task. If Windows denies that removal, delete the dashboard-managed `LibreHardwareMonitor` task in Task Scheduler as an administrator and exit the old instance. Separately managed LHM tasks and running copies require manual review, including verification of their current listener. To remove the new protected task, run the Program Files copy of `lhm.ps1` with `-Uninstall` from an administrator shell.

## Use

- **Edit layout:** click the ⚙ next to the host name, or use **Edit layout** in the tray menu.
  - Drag a card by its ⠿ handle to reorder.
  - Click any stat to hide or show it. **Hide card** removes a whole card, and the other cards widen to fill the space.
  - In the desktop strip, also pick **Size** (1/4, 1/3, 1/2 or 2/3 of the monitor, or Full), **Edge** (left, right, top, bottom) and, with several monitors, **Screen** (Auto or a display number).
  - The layout is saved to `%LOCALAPPDATA%\PcDashboard\layout.json` and shared between the strip and any browser view.
- **Tray icon:** Reload, Edit layout, Size, Monitor, Open settings file, and Exit. Exit frees the reserved space.
- **Sensor names:** the Cooling card shows LibreHardwareMonitor's sensor names. Many boards only report `Fan #2` or `Temperature #1`; rename them in LHM (right-click a sensor → **Rename**, e.g. `Pump` or `VRM`) and the dashboard picks up the new name. Click a row in edit mode to hide sensors you don't need.
- **Browser:** the same dashboard is at <http://127.0.0.1:8787>.
- **Uninstall** from a non-administrator PowerShell window:
  ```powershell
  powershell -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\Programs\PcDashboard\uninstall.ps1"
  ```
  Add `-RemoveSettings` to also delete the settings or `-RemoveLhm` to uninstall the per-user Winget copy of LHM. For a protected startup task, use the administrator removal command above. The PawnIO driver stays installed.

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
| `Rules` | `[]` | start an app when another one starts, and close it when that one exits (see below) |

### Rules

Each rule watches for one process. When it starts, the dashboard starts `Start` (unless it's already running). When the watched process has been gone for 10 seconds, the dashboard closes the app again (`CloseOnExit`). The 10 seconds keep a client that restarts while patching from closing your app. Example: start Blitz with League of Legends and close it afterwards.

```json
"Rules": [
  {
    "Name": "Blitz with League",
    "When": "LeagueClient",
    "Start": "%LOCALAPPDATA%\\Programs\\Blitz\\Blitz.exe"
  }
]
```

| Key | Default | Meaning |
|---|---|---|
| `Name` | `""` | label shown in the log |
| `Enabled` | `true` | `false` turns the rule off |
| `When` | — | process name to watch, as shown in Task Manager's **Details** tab (`.exe` optional) |
| `Start` | — | program to start; environment variables like `%LOCALAPPDATA%` are expanded |
| `Args` | `""` | arguments for `Start` |
| `CloseOnExit` | `true` | close the program once `When` has exited |
| `Close` | `""` | process name to close; empty = the `Start` program's name |

- The process list is checked every 3 seconds, without admin rights. Only processes in your own Windows session are watched or closed.
- Closing first asks the app's windows to close. Apps that only hide to the tray, like Blitz, are ended after 5 seconds.
- For League, use `LeagueClient`, not `League of Legends`. The game process exits after every match, while the client keeps running.
- Rules can only be edited in `config.json`, never from the dashboard page, because a rule runs a program. Restart the app after editing.
- In JSON, write each `\` in a path as `\\`. If the file can't be read, the app keeps it unchanged, runs with default settings and logs the problem in `error.log`.
- What the rules did is logged in `%LOCALAPPDATA%\PcDashboard\rules.log`.

Server environment variables, for running `server.js` yourself:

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
- **No temperatures ("temps off"):** follow the LibreHardwareMonitor setup above, then check that <http://127.0.0.1:8085/data.json> opens.
- **Space stays reserved after a crash:** start the app and exit it from the tray, or sign out and back in.
- **Errors:** see `%LOCALAPPDATA%\PcDashboard\error.log`.

## License

[MIT](LICENSE)
