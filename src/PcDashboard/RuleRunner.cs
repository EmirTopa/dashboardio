using System.Diagnostics;

namespace PcDashboard;

/// <summary>
/// Watches the process list and applies <see cref="Rule"/>s: start a program when the When process appears,
/// close it once the When process has been gone for a short grace period (clients restart while patching).
/// Polling, not WMI events: it needs no admin rights and costs a few milliseconds every few seconds.
/// </summary>
internal sealed class RuleRunner : IDisposable
{
    private const int PollMs = 3000;
    private static readonly TimeSpan ExitGrace = TimeSpan.FromSeconds(10);
    private static readonly TimeSpan CloseWait = TimeSpan.FromSeconds(5);

    private sealed class State
    {
        public bool Active;          // the When process counts as running
        public DateTime? GoneSince;  // when it was first seen missing
    }

    private readonly List<(Rule Rule, State State)> _rules;
    private readonly System.Threading.Timer _timer;
    private readonly int _session = Process.GetCurrentProcess().SessionId;
    private volatile bool _disposed;

    public RuleRunner(IEnumerable<Rule> rules)
    {
        _rules = (rules ?? Enumerable.Empty<Rule>())
            .Where(r => r != null && r.Enabled && Name(r.When) != "" && !string.IsNullOrWhiteSpace(r.Start))
            .Select(r => (r, new State()))
            .ToList();
        _timer = new System.Threading.Timer(_ => Tick(), null, Timeout.Infinite, Timeout.Infinite);
    }

    public int Count => _rules.Count;

    public void Start()
    {
        if (_rules.Count == 0) return;
        foreach (var (r, _) in _rules) Note($"watching '{r.When}' for rule '{Label(r)}'");
        _timer.Change(0, Timeout.Infinite);
    }

    private void Tick()
    {
        try
        {
            var running = RunningNames();
            var now = DateTime.UtcNow;
            foreach (var (r, s) in _rules)
            {
                if (_disposed) return;
                if (running.Contains(Name(r.When)))
                {
                    s.GoneSince = null;
                    if (s.Active) continue;
                    s.Active = true;
                    if (running.Contains(CloseName(r))) Note($"'{r.When}' started; '{CloseName(r)}' already running");
                    else Launch(r);
                }
                else if (s.Active)
                {
                    s.GoneSince ??= now;
                    if (now - s.GoneSince < ExitGrace) continue;
                    s.Active = false;
                    s.GoneSince = null;
                    if (r.CloseOnExit) CloseAll(r);
                }
            }
        }
        catch (Exception ex) { Program.Log(ex); }
        finally
        {
            if (!_disposed) try { _timer.Change(PollMs, Timeout.Infinite); } catch (ObjectDisposedException) { }
        }
    }

    private HashSet<string> RunningNames()
    {
        var set = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (var p in Process.GetProcesses())
        {
            using (p)
            {
                try { if (p.SessionId == _session) set.Add(p.ProcessName); } catch { /* exited meanwhile */ }
            }
        }
        return set;
    }

    private static void Launch(Rule r)
    {
        try
        {
            string path = Environment.ExpandEnvironmentVariables(r.Start.Trim().Trim('"'));
            var psi = new ProcessStartInfo(path, Environment.ExpandEnvironmentVariables(r.Args ?? "")) { UseShellExecute = true };
            string dir = Path.GetDirectoryName(path);
            if (!string.IsNullOrEmpty(dir) && Directory.Exists(dir)) psi.WorkingDirectory = dir;
            Process.Start(psi)?.Dispose();
            Note($"'{r.When}' started; started {path}");
        }
        catch (Exception ex) { Note($"rule '{Label(r)}': could not start {r.Start}: {ex.Message}"); }
    }

    /// <summary>Ask every instance in our session to close, then end the ones still running after a few seconds.</summary>
    private void CloseAll(Rule r)
    {
        string name = CloseName(r);
        if (name == "" || name.Equals(Name(r.When), StringComparison.OrdinalIgnoreCase)) return;
        var procs = Process.GetProcessesByName(name).Where(InSession).ToList();
        if (procs.Count == 0) { procs.ForEach(p => p.Dispose()); return; }
        try
        {
            foreach (var p in procs) try { p.CloseMainWindow(); } catch { }
            var deadline = DateTime.UtcNow + CloseWait;
            while (DateTime.UtcNow < deadline && !_disposed && procs.Any(Alive)) Thread.Sleep(250);
            int killed = 0;
            foreach (var p in procs.Where(Alive))
            {
                try { p.Kill(); killed++; } catch { /* exited, or not ours to end */ }
            }
            Note($"'{r.When}' exited; closed {name}" + (killed > 0 ? $" (ended {killed} process(es) that stayed open)" : ""));
        }
        catch (Exception ex) { Note($"rule '{Label(r)}': could not close {name}: {ex.Message}"); }
        finally { procs.ForEach(p => p.Dispose()); }
    }

    private bool InSession(Process p)
    {
        try { if (p.SessionId == _session) return true; } catch { }
        p.Dispose();
        return false;
    }

    private static bool Alive(Process p)
    {
        try { return !p.HasExited; } catch { return false; }
    }

    // Process names as Windows reports them: no folder, no ".exe".
    private static string Name(string s)
    {
        s = (s ?? "").Trim().Trim('"');
        if (s == "") return "";
        s = Path.GetFileName(s);
        return s.EndsWith(".exe", StringComparison.OrdinalIgnoreCase) ? s[..^4] : s;
    }

    private static string CloseName(Rule r) =>
        Name(string.IsNullOrWhiteSpace(r.Close) ? Environment.ExpandEnvironmentVariables(r.Start ?? "") : r.Close);

    private static string Label(Rule r) => string.IsNullOrWhiteSpace(r.Name) ? r.When : r.Name;

    private static void Note(string line)
    {
        try { File.AppendAllText(Path.Combine(Config.DataDir, "rules.log"), DateTime.Now + " " + line + Environment.NewLine); } catch { }
    }

    public void Dispose()
    {
        _disposed = true;
        _timer.Dispose();
    }
}
