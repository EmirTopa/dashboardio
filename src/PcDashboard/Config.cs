using System.Text.Json;

namespace PcDashboard;

internal sealed class Config
{
    public string Url { get; set; } = "http://127.0.0.1:8787/?embed=1";
    // Share of the monitor the dashboard takes: 1/4, 1/3, 1/2, 2/3 or 1/1 (whole monitor, not reserved).
    // Width of the monitor for left/right docking, height for top/bottom. Empty = use Width.
    public string Size { get; set; } = "1/3";
    public int Width { get; set; } = 640;          // physical pixels, only used when Size is empty
    public string Edge { get; set; } = "left";     // left | right | top | bottom
    public string Monitor { get; set; } = "";      // device name like \\.\DISPLAY2; empty = first non-primary screen, else primary
    // Start the bundled node server hidden at launch when nothing answers on ServerPort.
    public bool StartServer { get; set; } = true;
    public string NodePath { get; set; } = "";     // empty = find node.exe on PATH
    public string ServerScript { get; set; } = ""; // empty = server\server.js next to PcDashboard.exe
    public int ServerPort { get; set; } = 8787;
    // Start an app when another one starts, and close it again when that one exits. Edited here only, never from the page.
    public List<Rule> Rules { get; set; } = new();

    public static readonly string[] Sizes = { "1/4", "1/3", "1/2", "2/3", "1/1" };
    public static readonly string[] Edges = { "left", "right", "top", "bottom" };

    /// <summary>Size as a fraction (0..1], or null when Size is empty/invalid and Width applies.</summary>
    public double? Fraction()
    {
        var p = (Size ?? "").Split('/');
        if (p.Length == 2 && int.TryParse(p[0], out int a) && int.TryParse(p[1], out int b) && a > 0 && b > 0)
            return Math.Min(1.0, (double)a / b);
        return null;
    }

    public static string DataDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "PcDashboard");
    public static string FilePath => Path.Combine(DataDir, "config.json");
    private static readonly JsonSerializerOptions Json = new() { WriteIndented = true };
    // The file is edited by hand, so tolerate comments and trailing commas.
    private static readonly JsonSerializerOptions ReadJson = new() { ReadCommentHandling = JsonCommentHandling.Skip, AllowTrailingCommas = true };
    private bool _readOnly; // set when the file on disk could not be parsed: never overwrite it then

    public string ResolveServerScript() =>
        string.IsNullOrWhiteSpace(ServerScript) ? Path.Combine(AppContext.BaseDirectory, "server", "server.js") : ServerScript;

    /// <summary>Configured node.exe, else the first one on PATH, else the default installer location. Null when not found.</summary>
    public string ResolveNode()
    {
        if (!string.IsNullOrWhiteSpace(NodePath)) return File.Exists(NodePath) ? NodePath : null;
        var dirs = (Environment.GetEnvironmentVariable("PATH") ?? "").Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries).ToList();
        dirs.Add(Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles), "nodejs"));
        foreach (var d in dirs)
        {
            try
            {
                var p = Path.Combine(d.Trim().Trim('"'), "node.exe");
                if (File.Exists(p)) return p;
            }
            catch { /* malformed PATH entry */ }
        }
        return null;
    }

    public static Config Load()
    {
        Directory.CreateDirectory(DataDir);
        if (!File.Exists(FilePath))
        {
            var c = new Config();
            c.Save();
            return c;
        }
        try { return JsonSerializer.Deserialize<Config>(File.ReadAllText(FilePath), ReadJson) ?? new Config(); }
        catch (Exception ex)
        {
            // A hand-editing mistake must not wipe the file: keep it, run on defaults, and say where to look.
            Program.Log(new InvalidDataException(FilePath + " could not be read, so defaults are used until it is fixed (paths need \\\\). " + ex.Message, ex));
            return new Config { _readOnly = true };
        }
    }

    public void Save()
    {
        if (_readOnly) return;
        try { File.WriteAllText(FilePath, JsonSerializer.Serialize(this, Json)); } catch (Exception ex) { Program.Log(ex); }
    }
}

internal sealed class Rule
{
    public string Name { get; set; } = "";
    public bool Enabled { get; set; } = true;
    public string When { get; set; } = "";        // process name that triggers the rule, e.g. LeagueClient
    public string Start { get; set; } = "";       // program to start; environment variables like %LOCALAPPDATA% are expanded
    public string Args { get; set; } = "";
    public bool CloseOnExit { get; set; } = true; // close the program again once the When process has exited
    public string Close { get; set; } = "";       // process name to close; empty = the Start program's name
}
