using System.Text.Json;

namespace PcDashboard;

internal sealed class Config
{
    public string Url { get; set; } = "http://127.0.0.1:8787/?embed=1";
    public int Width { get; set; } = 640;          // physical pixels reserved on the docking edge
    public string Edge { get; set; } = "left";     // left | right | top | bottom
    public string Monitor { get; set; } = "";      // device name like \\.\DISPLAY2; empty = first non-primary screen, else primary
    // Start the bundled node server hidden at launch when nothing answers on ServerPort.
    public bool StartServer { get; set; } = true;
    public string NodePath { get; set; } = "";     // empty = find node.exe on PATH
    public string ServerScript { get; set; } = ""; // empty = server\server.js next to PcDashboard.exe
    public int ServerPort { get; set; } = 8787;

    public static string DataDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "PcDashboard");
    public static string FilePath => Path.Combine(DataDir, "config.json");
    private static readonly JsonSerializerOptions Json = new() { WriteIndented = true };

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
        try
        {
            if (File.Exists(FilePath)) return JsonSerializer.Deserialize<Config>(File.ReadAllText(FilePath)) ?? new Config();
        }
        catch (Exception ex) { Program.Log(ex); }
        var c = new Config();
        c.Save();
        return c;
    }

    public void Save()
    {
        try { File.WriteAllText(FilePath, JsonSerializer.Serialize(this, Json)); } catch (Exception ex) { Program.Log(ex); }
    }
}
