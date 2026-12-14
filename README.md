<div align="center">
  <img src="assets/dashboardio.svg" width="92" height="92" alt="">
  <h1>Dashboardio</h1>
  <p>Keep PC stats, Claude Code, and Codex usage in view while you work.</p>
  <p>
    <a href="https://github.com/EmirTopa/dashboardio/releases/latest"><strong>Download for Windows</strong></a>
    &nbsp; · &nbsp; <a href="docs/guide.md">Guide</a>
    &nbsp; · &nbsp; <a href="docs/guide.md#build-from-source">Build from source</a>
    &nbsp; · &nbsp; <a href="LICENSE">MIT license</a>
  </p>
  <img src="docs/images/docked-dashboard.png" width="640" alt="Dashboardio showing CPU and GPU gauges, temperature trends, memory use, disk activity, and network speeds">
</div>

## Choose what stays visible

Dock Dashboardio to any edge of a monitor. Windows reserves that space, so even maximized apps leave your stats visible. Have a spare screen? Give it the whole dashboard.

- **Hardware** — Watch CPU and GPU load, memory, disk activity, network speeds, and [optional temperature and fan sensors](docs/guide.md#librehardwaremonitor).
- **AI usage** — See how much of your Claude Code and Codex limits you’ve used, when they reset, and which sessions need attention.
- **Layout** — Drag cards into place and hide individual readings. The desktop and [local browser view](http://127.0.0.1:8787) share your layout.

## Get started

1. Download **Dashboardio-Setup.exe** from the [latest release](https://github.com/EmirTopa/dashboardio/releases/latest) for Windows 10 or 11 (x64). If you only see a ZIP, use the [instructions for that version](docs/guide.md#installation-and-updates).
2. Run Setup without administrator privileges. Choose whether to launch at sign-in and enable hardware sensors.
3. Open **⋯** to choose your monitor, edge, and size. Select **Edit layout** to rearrange cards.

The installer is unsigned, so Windows may show an unknown publisher warning.

<details>
<summary><strong>How do updates work?</strong></summary>

Installed releases check GitHub at startup and every six hours. Select **Update available** to read the release notes, update now, or wait until later. Dashboardio verifies the signed update and installer checksum before installation.

</details>

<details>
<summary><strong>What data leaves my PC?</strong></summary>

The dashboard listens on localhost by default. It reads session logs on your PC, uses your existing Claude Code login to ask Anthropic for usage limits, and checks GitHub for updates. [Privacy and credentials](docs/guide.md#privacy-and-credentials)

</details>

[Settings](docs/guide.md#configure) · [Troubleshooting](docs/guide.md#troubleshooting) · [Report an issue](https://github.com/EmirTopa/dashboardio/issues)
