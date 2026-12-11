using System.Runtime.InteropServices;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace PcDashboard;

/// <summary>
/// Borderless window registered as a Windows AppBar (same mechanism as the taskbar):
/// the docked strip is removed from the monitor's work area, so maximized and snapped
/// windows stay out of it. Hosts the dashboard page in WebView2.
/// </summary>
internal sealed class DashboardForm : Form
{
    private readonly Config _cfg;
    private readonly WebView2 _web = new();
    private readonly NotifyIcon _tray = new();
    private readonly System.Windows.Forms.Timer _watch = new() { Interval = 5000 };
    private readonly System.Windows.Forms.Timer _retry = new() { Interval = 5000 };
    private readonly System.Windows.Forms.Timer _serverWatch = new() { Interval = 15000 };
    private readonly RuleRunner _rules;
    private int _ensuring; // 1 while an EnsureServer run is in flight
    private readonly uint _callbackMsg = Native.RegisterWindowMessage("PcDashboardAppBarMsg");
    private readonly uint _taskbarCreatedMsg = Native.RegisterWindowMessage("TaskbarCreated");
    private bool _registered, _docking, _closing;
    private volatile string _serverProblem;
    private Native.RECT _lastRect;
    private string _lastMonitor;

    public DashboardForm(Config cfg)
    {
        _cfg = cfg;
        _rules = new RuleRunner(cfg.Rules);
        Text = "PC Dashboard";
        FormBorderStyle = FormBorderStyle.None;
        ShowInTaskbar = false;
        StartPosition = FormStartPosition.Manual;
        BackColor = Color.FromArgb(11, 13, 16);
        TopMost = true;

        _web.Dock = DockStyle.Fill;
        _web.DefaultBackgroundColor = BackColor;
        Controls.Add(_web);

        BuildTray();
        _watch.Tick += (_, _) => DockBar();
        _retry.Tick += (_, _) => { _retry.Stop(); KickServer(); _web.CoreWebView2?.Navigate(_cfg.Url); };
        // The page keeps polling on its own, so a crashed server never fails a navigation: probe it on a timer too.
        _serverWatch.Tick += (_, _) => KickServer();
    }

    // Tool window: no Alt-Tab entry; no-activate: clicking it doesn't steal focus from your work.
    protected override CreateParams CreateParams
    {
        get
        {
            var cp = base.CreateParams;
            cp.ExStyle |= Native.WS_EX_TOOLWINDOW | Native.WS_EX_NOACTIVATE;
            return cp;
        }
    }

    protected override bool ShowWithoutActivation => true;

    protected override async void OnLoad(EventArgs e)
    {
        base.OnLoad(e);
        DockBar();
        _watch.Start();
        KickServer();
        _serverWatch.Start();
        _rules.Start();
        try
        {
            var env = await CoreWebView2Environment.CreateAsync(null, Path.Combine(Config.DataDir, "WebView2"));
            await _web.EnsureCoreWebView2Async(env);
            var s = _web.CoreWebView2.Settings;
            s.AreDefaultContextMenusEnabled = false;
            s.IsZoomControlEnabled = false;
            s.IsStatusBarEnabled = false;
            s.AreBrowserAcceleratorKeysEnabled = false;
            _web.CoreWebView2.WebMessageReceived += OnWebMessage;
            // The node server may not be up yet at logon: keep retrying until it answers.
            _web.CoreWebView2.NavigationCompleted += (_, a) =>
            {
                if (a.IsSuccess) return;
                if (_serverProblem != null) ShowProblem();
                _retry.Start();
            };
            _web.CoreWebView2.Navigate(_cfg.Url);
        }
        catch (Exception ex) { Program.Log(ex); }
    }

    // ------------------------------------------------------------------ page bridge
    // The dashboard's edit mode changes size/edge through these messages; only our own dashboard page is listened to.

    private void OnWebMessage(object sender, CoreWebView2WebMessageReceivedEventArgs a)
    {
        try
        {
            var origin = new Uri(_cfg.Url).GetLeftPart(UriPartial.Authority);
            if (!a.Source.StartsWith(origin + "/", StringComparison.OrdinalIgnoreCase)) return;
            using var doc = System.Text.Json.JsonDocument.Parse(a.WebMessageAsJson);
            var root = doc.RootElement;
            string type = root.TryGetProperty("type", out var t) ? t.GetString() : null;
            string value = root.TryGetProperty("value", out var v) && v.ValueKind == System.Text.Json.JsonValueKind.String ? v.GetString() : null;
            switch (type)
            {
                case "size" when Config.Sizes.Contains(value): SetSize(value); break;
                case "edge" when Config.Edges.Contains(value): _cfg.Edge = value; _cfg.Save(); DockBar(); break;
                case "monitor" when value != null: SetMonitor(value); break;
            }
            PostState();
        }
        catch (Exception ex) { Program.Log(ex); }
    }

    private void SetSize(string size)
    {
        _cfg.Size = size;
        _cfg.Save();
        DockBar();
        PostState();
    }

    /// <summary>Dock on another monitor. "" = automatic (first non-primary screen, else the primary one).</summary>
    private void SetMonitor(string deviceName)
    {
        if (deviceName != "" && !Screen.AllScreens.Any(s => s.DeviceName.Equals(deviceName, StringComparison.OrdinalIgnoreCase))) return;
        if (string.Equals(_cfg.Monitor ?? "", deviceName, StringComparison.OrdinalIgnoreCase)) return;
        _cfg.Monitor = deviceName;
        _cfg.Save();
        // Give the old monitor its space back before reserving on the new one.
        ReleaseAppBar();
        DockBar();
        PostState();
    }

    /// <summary>Screens in left-to-right, top-to-bottom order, numbered the way the tray menu and edit bar show them.</summary>
    private static Screen[] OrderedScreens() =>
        Screen.AllScreens.OrderBy(s => s.Bounds.Left).ThenBy(s => s.Bounds.Top).ToArray();

    /// <summary>Windows' own number from \\.\DISPLAYn, else the position in the list.</summary>
    private static int ScreenNumber(Screen s, int i)
    {
        var digits = new string(s.DeviceName.Reverse().TakeWhile(char.IsDigit).Reverse().ToArray());
        return int.TryParse(digits, out int n) ? n : i + 1;
    }

    private static string ScreenLabel(Screen s, int i) =>
        $"Display {ScreenNumber(s, i)} — {s.Bounds.Width}×{s.Bounds.Height}" + (s.Primary ? " (primary)" : "");

    private void PostState()
    {
        var screens = OrderedScreens();
        var json = System.Text.Json.JsonSerializer.Serialize(new
        {
            type = "host",
            size = _cfg.Fraction().HasValue ? _cfg.Size : "",
            edge = _cfg.Edge.ToLowerInvariant(),
            monitor = _cfg.Monitor ?? "",
            monitors = screens.Select((s, i) => new { id = s.DeviceName, label = ScreenLabel(s, i), n = ScreenNumber(s, i), primary = s.Primary }),
        });
        try { _web.CoreWebView2?.PostWebMessageAsJson(json); } catch (Exception ex) { Program.Log(ex); }
    }

    /// <summary>Run EnsureServer in the background, at most one at a time.</summary>
    private void KickServer()
    {
        if (Interlocked.Exchange(ref _ensuring, 1) == 1) return;
        Task.Run(() => { try { EnsureServer(); } finally { Volatile.Write(ref _ensuring, 0); } });
    }

    /// <summary>Start the node stats server hidden if nothing is listening on its port.</summary>
    private void EnsureServer()
    {
        try
        {
            if (!_cfg.StartServer) return;
            using (var probe = new System.Net.Sockets.TcpClient())
            {
                try { if (probe.ConnectAsync("127.0.0.1", _cfg.ServerPort).Wait(1500) && probe.Connected) return; } catch { }
            }
            var node = _cfg.ResolveNode();
            var script = _cfg.ResolveServerScript();
            if (node == null) { _serverProblem = "Node.js was not found. Install it (winget install OpenJS.NodeJS.LTS), then choose Reload from the tray icon."; return; }
            if (!File.Exists(script)) { _serverProblem = "Server script not found: " + script + ". Set ServerScript in the settings file."; return; }
            var psi = new System.Diagnostics.ProcessStartInfo(node, "\"" + script + "\"")
            {
                WorkingDirectory = Path.GetDirectoryName(script),
                UseShellExecute = false,
                CreateNoWindow = true,
            };
            psi.Environment["PORT"] = _cfg.ServerPort.ToString();
            System.Diagnostics.Process.Start(psi);
            _serverProblem = null;
        }
        catch (Exception ex) { _serverProblem = "Could not start the server: " + ex.Message; Program.Log(ex); }
    }

    private void ShowProblem()
    {
        var msg = System.Net.WebUtility.HtmlEncode(_serverProblem);
        _web.CoreWebView2?.NavigateToString(
            "<html><body style=\"background:#0b0d10;color:#e6e9ee;font:15px 'Segoe UI',sans-serif;padding:24px\">" +
            "<h3 style=\"color:#f2b84b\">PC Dashboard</h3><p>" + msg + "</p>" +
            "<p style=\"color:#8a94a3\">Settings: " + System.Net.WebUtility.HtmlEncode(Config.FilePath) + "</p></body></html>");
    }

    // ------------------------------------------------------------------ AppBar

    private Screen TargetScreen()
    {
        var all = Screen.AllScreens;
        if (!string.IsNullOrEmpty(_cfg.Monitor))
            return all.FirstOrDefault(s => s.DeviceName.Equals(_cfg.Monitor, StringComparison.OrdinalIgnoreCase));
        // Single-monitor machines: dock on the primary screen.
        return all.FirstOrDefault(s => !s.Primary) ?? (all.Length == 1 ? all[0] : null);
    }

    private uint EdgeCode => _cfg.Edge.ToLowerInvariant() switch
    {
        "right" => Native.ABE_RIGHT,
        "top" => Native.ABE_TOP,
        "bottom" => Native.ABE_BOTTOM,
        _ => Native.ABE_LEFT,
    };

    /// <summary>Reserve the strip on the target monitor and place the window in it. Safe to call repeatedly.</summary>
    private void DockBar()
    {
        if (_docking || _closing || !IsHandleCreated) return;
        _docking = true;
        try
        {
            var screen = TargetScreen();
            if (screen == null)
            {
                // Monitor asleep or unplugged: give the space back and hide rather than jump to another screen.
                if (_registered) { ReleaseAppBar(); Hide(); }
                return;
            }

            var frac = _cfg.Fraction();
            if (frac >= 1.0)
            {
                // Whole monitor: reserving all of it would leave other windows no work area, so cover it as a normal window.
                ReleaseAppBar();
                TopMost = false;
                var w = Native.WorkArea(screen.Bounds);
                if (!w.Equals(_lastRect) || _lastMonitor != screen.DeviceName || !Visible)
                {
                    _lastRect = w;
                    _lastMonitor = screen.DeviceName;
                    if (!Visible) Show();
                    Native.SetWindowPos(Handle, Native.HWND_NOTOPMOST, w.left, w.top, w.right - w.left, w.bottom - w.top, Native.SWP_NOACTIVATE);
                }
                return;
            }

            var abd = NewData();
            if (!_registered)
            {
                abd.uCallbackMessage = _callbackMsg;
                Native.SHAppBarMessage(Native.ABM_NEW, ref abd);
                _registered = true;
                TopMost = true;
                _lastRect = default;
            }

            var b = screen.Bounds;
            bool vertical = EdgeCode == Native.ABE_LEFT || EdgeCode == Native.ABE_RIGHT;
            int size = frac.HasValue
                ? (int)Math.Round((vertical ? b.Width : b.Height) * frac.Value)
                : Math.Max(160, _cfg.Width);
            abd.uEdge = EdgeCode;
            abd.rc = new Native.RECT { left = b.Left, top = b.Top, right = b.Right, bottom = b.Bottom };
            Native.SHAppBarMessage(Native.ABM_QUERYPOS, ref abd);
            switch (abd.uEdge)
            {
                case Native.ABE_LEFT: abd.rc.right = abd.rc.left + size; break;
                case Native.ABE_RIGHT: abd.rc.left = abd.rc.right - size; break;
                case Native.ABE_TOP: abd.rc.bottom = abd.rc.top + size; break;
                default: abd.rc.top = abd.rc.bottom - size; break;
            }
            Native.SHAppBarMessage(Native.ABM_SETPOS, ref abd);

            // Keep clear of this monitor's own taskbar along the other axis.
            var r = abd.rc;
            var work = Native.WorkArea(screen.Bounds);
            if (abd.uEdge == Native.ABE_LEFT || abd.uEdge == Native.ABE_RIGHT) { r.top = Math.Max(r.top, work.top); r.bottom = Math.Min(r.bottom, work.bottom); }
            else { r.left = Math.Max(r.left, work.left); r.right = Math.Min(r.right, work.right); }

            if (!r.Equals(_lastRect) || _lastMonitor != screen.DeviceName || !Visible)
            {
                _lastRect = r;
                _lastMonitor = screen.DeviceName;
                if (!Visible) Show();
                Native.SetWindowPos(Handle, TopMost ? Native.HWND_TOPMOST : Native.HWND_NOTOPMOST, r.left, r.top, r.right - r.left, r.bottom - r.top, Native.SWP_NOACTIVATE);
            }
        }
        catch (Exception ex) { Program.Log(ex); }
        finally { _docking = false; }
    }

    public void ReleaseAppBar()
    {
        if (!_registered) return;
        _registered = false;
        _lastRect = default;
        try { var abd = NewData(); Native.SHAppBarMessage(Native.ABM_REMOVE, ref abd); } catch { }
    }

    private Native.APPBARDATA NewData() => new() { cbSize = Marshal.SizeOf<Native.APPBARDATA>(), hWnd = Handle };

    protected override void WndProc(ref Message m)
    {
        if (m.Msg == (int)_callbackMsg)
        {
            switch ((uint)m.WParam)
            {
                case Native.ABN_POSCHANGED:
                    BeginInvoke(DockBar);
                    break;
                case Native.ABN_FULLSCREENAPP:
                    // Let fullscreen games/videos on this monitor cover the dashboard; come back on top afterwards.
                    bool fullscreen = m.LParam != IntPtr.Zero && Native.ForegroundOnMonitor(Handle);
                    TopMost = !fullscreen;
                    if (!fullscreen) Native.SetWindowPos(Handle, Native.HWND_TOPMOST, 0, 0, 0, 0, Native.SWP_NOMOVE | Native.SWP_NOSIZE | Native.SWP_NOACTIVATE);
                    break;
            }
        }
        else if (m.Msg == (int)_taskbarCreatedMsg)
        {
            _registered = false; // Explorer restarted and forgot every appbar
            BeginInvoke(DockBar);
        }
        else if (m.Msg == Native.WM_DISPLAYCHANGE || m.Msg == Native.WM_DPICHANGED)
        {
            BeginInvoke(DockBar);
            if (m.Msg == Native.WM_DISPLAYCHANGE) BeginInvoke(PostState); // monitor list for the edit bar
        }
        base.WndProc(ref m);
    }

    protected override void OnFormClosing(FormClosingEventArgs e)
    {
        _closing = true;
        _watch.Stop();
        _retry.Stop();
        _serverWatch.Stop();
        _rules.Dispose();
        ReleaseAppBar();
        _tray.Visible = false;
        base.OnFormClosing(e);
    }

    // ------------------------------------------------------------------ tray

    private void BuildTray()
    {
        var menu = new ContextMenuStrip();
        menu.Items.Add("Reload dashboard", null, (_, _) => { KickServer(); _web.CoreWebView2?.Navigate(_cfg.Url); });
        menu.Items.Add("Open settings file", null, (_, _) =>
        {
            try { System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo(Config.FilePath) { UseShellExecute = true }); }
            catch (Exception ex) { Program.Log(ex); }
        });
        menu.Items.Add("Edit layout", null, (_, _) =>
        {
            try { _web.CoreWebView2?.PostWebMessageAsJson("{\"type\":\"edit\"}"); } catch (Exception ex) { Program.Log(ex); }
        });
        var sizes = new ToolStripMenuItem("Size");
        foreach (var s in Config.Sizes)
        {
            string size = s;
            sizes.DropDownItems.Add(new ToolStripMenuItem(s == "1/1" ? "Full monitor" : s + " of monitor", null, (_, _) => SetSize(size)) { Tag = s });
        }
        // Size can also change from the page, so refresh the check marks each time the menu opens.
        sizes.DropDownOpening += (_, _) =>
        {
            foreach (ToolStripMenuItem i in sizes.DropDownItems) i.Checked = (string)i.Tag == _cfg.Size;
        };
        menu.Items.Add(sizes);
        // Screens come and go, so list them fresh each time the menu opens.
        var monitors = new ToolStripMenuItem("Monitor");
        monitors.DropDownItems.Add("(loading)");
        monitors.DropDownOpening += (_, _) =>
        {
            monitors.DropDownItems.Clear();
            string current = _cfg.Monitor ?? "";
            monitors.DropDownItems.Add(new ToolStripMenuItem("Auto (first secondary screen)", null, (_, _) => SetMonitor("")) { Checked = current == "" });
            var screens = OrderedScreens();
            for (int i = 0; i < screens.Length; i++)
            {
                string id = screens[i].DeviceName;
                monitors.DropDownItems.Add(new ToolStripMenuItem(ScreenLabel(screens[i], i), null, (_, _) => SetMonitor(id))
                {
                    Checked = id.Equals(current, StringComparison.OrdinalIgnoreCase),
                });
            }
        };
        menu.Items.Add(monitors);
        menu.Items.Add(new ToolStripSeparator());
        menu.Items.Add("Exit (free the space)", null, (_, _) => Close());

        _tray.Icon = MakeIcon();
        _tray.Text = "PC Dashboard";
        _tray.ContextMenuStrip = menu;
        _tray.Visible = true;
    }

    private static Icon MakeIcon()
    {
        using var bmp = new Bitmap(32, 32);
        using (var g = Graphics.FromImage(bmp))
        {
            g.SmoothingMode = System.Drawing.Drawing2D.SmoothingMode.AntiAlias;
            g.Clear(Color.Transparent);
            using var bg = new SolidBrush(Color.FromArgb(20, 24, 29));
            g.FillRectangle(bg, 2, 2, 28, 28);
            using var c1 = new SolidBrush(Color.FromArgb(90, 169, 255));
            using var c2 = new SolidBrush(Color.FromArgb(126, 227, 107));
            using var c3 = new SolidBrush(Color.FromArgb(232, 145, 107));
            g.FillRectangle(c1, 6, 16, 5, 11);
            g.FillRectangle(c2, 13.5f, 9, 5, 18);
            g.FillRectangle(c3, 21, 5, 5, 22);
        }
        return Icon.FromHandle(bmp.GetHicon());
    }
}
