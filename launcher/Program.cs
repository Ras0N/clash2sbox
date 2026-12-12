namespace Clash2Sbox.Launcher;

static class Program
{
    [STAThread]
    static void Main()
    {
        ApplicationConfiguration.Initialize();
        // Avoid WinForms default error UI (plays Exclamation) for stray async exceptions.
        Application.SetUnhandledExceptionMode(UnhandledExceptionMode.CatchException);
        Application.ThreadException += (_, e) =>
        {
            DebugLog("UI thread exception: " + e.Exception.Message);
        };
        AppDomain.CurrentDomain.UnhandledException += (_, e) =>
        {
            if (e.ExceptionObject is Exception ex)
            {
                DebugLog("Unhandled: " + ex.Message);
            }
        };
        Application.Run(new MainForm());
    }

    private static void DebugLog(string message)
    {
        try { System.Diagnostics.Debug.WriteLine("[launcher] " + message); } catch { }
    }
}
