using System.Text.Json;

namespace Clash2Sbox.Launcher;

internal sealed class LauncherSettings
{
    public string ExePath { get; set; } = "";
    public int Port { get; set; } = 8889;
    // 兼容旧版 launcher-settings.json 中的 Listen 字段（如 ":8889"）
    public string? Listen { get; set; }
    public string DataDir { get; set; } = "";
    public bool AllowLan { get; set; }

    private static string SettingsPath =>
        Path.Combine(AppContext.BaseDirectory, "launcher-settings.json");

    public static LauncherSettings Load()
    {
        try
        {
            if (File.Exists(SettingsPath))
            {
                var json = File.ReadAllText(SettingsPath);
                var loaded = JsonSerializer.Deserialize<LauncherSettings>(json) ?? new LauncherSettings();
                loaded.NormalizePort();
                loaded.ApplyDefaults();
                return loaded;
            }
        }
        catch
        {
            // ignore corrupt settings
        }

        var s = new LauncherSettings();
        s.ApplyDefaults();
        return s;
    }

    public void NormalizePort()
    {
        if (Port is >= 1 and <= 65535)
        {
            return;
        }

        if (!string.IsNullOrWhiteSpace(Listen))
        {
            var raw = Listen.Trim().TrimStart(':');
            if (int.TryParse(raw, out var p) && p is >= 1 and <= 65535)
            {
                Port = p;
                return;
            }
        }

        Port = 8889;
    }

    public void ApplyDefaults()
    {
        if (string.IsNullOrWhiteSpace(ExePath))
        {
            ExePath = FindDefaultExe() ?? "";
        }

        if (string.IsNullOrWhiteSpace(DataDir))
        {
            var exeDir = !string.IsNullOrWhiteSpace(ExePath)
                ? Path.GetDirectoryName(ExePath)
                : null;
            var root = exeDir != null
                ? Directory.GetParent(exeDir)?.FullName
                : Directory.GetParent(AppContext.BaseDirectory)?.Parent?.Parent?.Parent?.FullName;
            DataDir = root != null
                ? Path.Combine(root, "data")
                : Path.Combine(AppContext.BaseDirectory, "data");
        }

        NormalizePort();
        Listen = $":{Port}";
    }

    public void Save()
    {
        NormalizePort();
        Listen = $":{Port}";
        var json = JsonSerializer.Serialize(this, new JsonSerializerOptions { WriteIndented = true });
        File.WriteAllText(SettingsPath, json);
    }

    public static string? FindDefaultExe()
    {
        var candidates = new[]
        {
            Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "clash2sbox.exe")),
            Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "clash2sbox.exe")),
            Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", "..", "bin", "clash2sbox.exe")),
            Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "..", "..", "..", "..", "bin", "clash2sbox.exe")),
        };

        // Also search from repo root relative to launcher project output
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        for (var i = 0; i < 6 && dir != null; i++, dir = dir.Parent)
        {
            candidates = candidates.Append(Path.Combine(dir.FullName, "bin", "clash2sbox.exe")).ToArray();
            candidates = candidates.Append(Path.Combine(dir.FullName, "clash2sbox.exe")).ToArray();
        }

        return candidates.FirstOrDefault(File.Exists);
    }
}
