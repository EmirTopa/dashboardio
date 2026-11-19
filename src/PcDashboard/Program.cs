namespace PcDashboard;

internal static class Program
{
    [STAThread]
    private static void Main()
    {
        // One instance only: two instances would reserve the strip twice.
        using var mutex = new Mutex(true, @"Local\PcDashboardAppBar", out bool first);
        if (!first) return;

        ApplicationConfiguration.Initialize();
        var form = new DashboardForm(Config.Load());

        // Release the reserved screen area on any exit path we get to observe.
        Application.ThreadException += (_, e) => { form.ReleaseAppBar(); Log(e.Exception); Application.Exit(); };
        AppDomain.CurrentDomain.UnhandledException += (_, e) => { form.ReleaseAppBar(); Log(e.ExceptionObject as Exception); };
        AppDomain.CurrentDomain.ProcessExit += (_, _) => form.ReleaseAppBar();

        Application.Run(form);
    }

    internal static void Log(Exception ex)
    {
        try { File.AppendAllText(Path.Combine(Config.DataDir, "error.log"), DateTime.Now + " " + ex + Environment.NewLine); } catch { }
    }
}
