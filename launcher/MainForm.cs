using System.Diagnostics;
using System.Net.Http;
using System.Text;
using System.Text.Json;

namespace Clash2Sbox.Launcher;

public enum LogKind
{
    Info,    // [*]
    Success, // [+]
    Fail,    // [-]
    Warn,    // [!]
}

public sealed class MainForm : Form
{
    private readonly TextBox _exePath = new();
    private readonly NumericUpDown _port = new();
    private readonly CheckBox _allowLan = new();
    private readonly TextBox _dataDir = new();
    private readonly Label _statusText = new();
    private readonly Label _metaText = new();
    private readonly Button _btnStart = new();
    private readonly Button _btnStop = new();
    private readonly Button _btnOpen = new();
    private readonly Button _btnBrowseExe = new();
    private readonly Button _btnBrowseData = new();
    private readonly Button _btnClearLog = new();
    private readonly RichTextBox _log = new();
    private readonly System.Windows.Forms.Timer _timer = new();
    private readonly HttpClient _http = new() { Timeout = Timeout.InfiniteTimeSpan };
    private readonly SemaphoreSlim _pollLock = new(1, 1);
    private readonly object _logSync = new();

    private Process? _process;
    private bool _ownedByUs;
    private KillOnCloseJob? _job;
    private LauncherSettings _settings = LauncherSettings.Load();
    private bool _refreshing;
    private bool _closing;
    private int _logLines;
    private string? _lastHealthKey;

    public MainForm()
    {
        Text = "clash2sbox 启动器";
        StartPosition = FormStartPosition.CenterScreen;
        MinimumSize = new Size(640, 520);
        ClientSize = new Size(720, 560);
        Font = SystemFonts.MessageBoxFont ?? new Font("Microsoft YaHei UI", 9F);
        AutoScaleMode = AutoScaleMode.Font;

        _settings.ApplyDefaults();
        BuildUi();

        _exePath.Text = _settings.ExePath;
        _port.Value = Math.Clamp(_settings.Port, (int)_port.Minimum, (int)_port.Maximum);
        _allowLan.Checked = _settings.AllowLan;
        _dataDir.Text = _settings.DataDir;

        _btnBrowseExe.Click += (_, _) => BrowseExe();
        _btnBrowseData.Click += (_, _) => BrowseData();
        _btnStart.Click += async (_, _) => await StartServiceAsync();
        _btnStop.Click += (_, _) => StopService();
        _btnOpen.Click += (_, _) => OpenWeb();
        _btnClearLog.Click += (_, _) =>
        {
            lock (_logSync)
            {
                _log.Clear();
                _logLines = 0;
            }
        };

        FormClosing += (_, _) =>
        {
            _closing = true;
            PersistSettings();
            _timer.Stop();
            // Child is in a kill-on-close job; also kill explicitly for immediate cleanup.
            StopOwnedService(quiet: true);
            try { _job?.Dispose(); } catch { }
            _job = null;
            try { _http.Dispose(); } catch { }
            try { _pollLock.Dispose(); } catch { }
        };

        _timer.Interval = 30_000;
        _timer.Tick += async (_, _) =>
        {
            try
            {
                if (_closing || IsDisposed) return;
                await RefreshStatusAsync(fromTimer: true);
            }
            catch (Exception ex)
            {
                // Never let timer exceptions surface as WinForms Exclamation UI/sound.
                System.Diagnostics.Debug.WriteLine("[launcher] poll: " + ex.Message);
            }
        };
        _timer.Start();

        Shown += async (_, _) =>
        {
            AppendLog(LogKind.Info, "启动器已打开（关闭启动器会停止由其拉起的服务进程）");
            NoteExternalProcess();
            try { await RefreshStatusAsync(fromTimer: false); }
            catch (Exception ex) { AppendLog(LogKind.Warn, "首次状态检查失败：" + ex.Message); }
        };
    }

    private void BuildUi()
    {
        var root = new TableLayoutPanel
        {
            Dock = DockStyle.Fill,
            ColumnCount = 1,
            RowCount = 4,
            Padding = new Padding(12),
        };
        root.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100F));
        root.RowStyles.Add(new RowStyle(SizeType.Absolute, 70));   // status
        root.RowStyles.Add(new RowStyle(SizeType.Absolute, 148));  // config (3 rows)
        root.RowStyles.Add(new RowStyle(SizeType.Absolute, 48));   // buttons
        root.RowStyles.Add(new RowStyle(SizeType.Percent, 100F));  // log
        Controls.Add(root);

        root.Controls.Add(BuildStatusGroup(), 0, 0);
        root.Controls.Add(BuildConfigGroup(), 0, 1);
        root.Controls.Add(BuildButtonRow(), 0, 2);
        root.Controls.Add(BuildLogGroup(), 0, 3);
    }

    private Control BuildStatusGroup()
    {
        var box = new GroupBox
        {
            Text = "服务状态",
            Dock = DockStyle.Fill,
            Padding = new Padding(10, 8, 10, 8),
        };

        var layout = new TableLayoutPanel
        {
            Dock = DockStyle.Fill,
            ColumnCount = 1,
            RowCount = 2,
        };
        layout.RowStyles.Add(new RowStyle(SizeType.Absolute, 24));
        layout.RowStyles.Add(new RowStyle(SizeType.Percent, 100F));

        _statusText.Text = "已停止";
        _statusText.Dock = DockStyle.Fill;
        _statusText.TextAlign = ContentAlignment.MiddleLeft;
        _statusText.Font = new Font(Font, FontStyle.Bold);
        _statusText.ForeColor = Color.Firebrick;

        _metaText.Text = "等待检测服务状态…";
        _metaText.Dock = DockStyle.Fill;
        _metaText.TextAlign = ContentAlignment.TopLeft;
        _metaText.AutoEllipsis = true;
        _metaText.ForeColor = SystemColors.GrayText;

        layout.Controls.Add(_statusText, 0, 0);
        layout.Controls.Add(_metaText, 0, 1);
        box.Controls.Add(layout);
        return box;
    }

    private Control BuildConfigGroup()
    {
        var box = new GroupBox
        {
            Text = "启动配置",
            Dock = DockStyle.Fill,
            Padding = new Padding(10, 8, 10, 8),
            Margin = new Padding(0, 6, 0, 0),
        };

        // 行1: 服务程序 + 浏览 + 监听端口 + spinbox
        // 行2: 数据目录 + 浏览
        // 行3: 允许局域网
        var layout = new TableLayoutPanel
        {
            Dock = DockStyle.Fill,
            ColumnCount = 5,
            RowCount = 3,
        };
        layout.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 80));  // label
        layout.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100F)); // path
        layout.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 78));  // browse
        layout.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 80));  // port label
        layout.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 100)); // port spin
        layout.RowStyles.Add(new RowStyle(SizeType.Absolute, 36));
        layout.RowStyles.Add(new RowStyle(SizeType.Absolute, 36));
        layout.RowStyles.Add(new RowStyle(SizeType.Absolute, 32));

        _port.Minimum = 1;
        _port.Maximum = 65535;
        _port.Value = 8889;
        _port.Width = 90;
        _port.Dock = DockStyle.Fill;
        _port.Margin = new Padding(0, 4, 0, 4);
        _port.TextAlign = HorizontalAlignment.Left;

        _allowLan.Text = "允许局域网访问 (--allow-lan)";
        _allowLan.Dock = DockStyle.Fill;
        _allowLan.AutoSize = true;
        _allowLan.Margin = new Padding(0, 4, 0, 0);

        // row 0: 服务程序 | path | browse | 监听端口 | spin
        layout.Controls.Add(MakeLabel("服务程序"), 0, 0);
        layout.Controls.Add(WrapFill(_exePath), 1, 0);
        layout.Controls.Add(WrapBrowseButton(_btnBrowseExe), 2, 0);
        layout.Controls.Add(MakeLabel("监听端口"), 3, 0);
        layout.Controls.Add(_port, 4, 0);

        // row 1: 数据目录 | path（跨到端口列） | browse（最右侧）
        layout.Controls.Add(MakeLabel("数据目录"), 0, 1);
        var dataPath = WrapFill(_dataDir);
        layout.Controls.Add(dataPath, 1, 1);
        layout.SetColumnSpan(dataPath, 3);
        layout.Controls.Add(WrapBrowseButton(_btnBrowseData), 4, 1);

        layout.Controls.Add(_allowLan, 1, 2);
        layout.SetColumnSpan(_allowLan, 4);

        box.Controls.Add(layout);
        return box;
    }

    private static Label MakeLabel(string text) => new()
    {
        Text = text,
        Dock = DockStyle.Fill,
        TextAlign = ContentAlignment.MiddleLeft,
        AutoSize = false,
    };

    private static Panel WrapFill(Control control)
    {
        var host = new Panel
        {
            Dock = DockStyle.Fill,
            Margin = new Padding(0, 4, 6, 4),
        };
        control.Dock = DockStyle.Fill;
        control.AutoSize = false;
        host.Controls.Add(control);
        return host;
    }

    private static Panel WrapBrowseButton(Button browse)
    {
        browse.Text = "浏览…";
        browse.AutoSize = false;
        browse.Size = new Size(72, 28);
        browse.FlatStyle = FlatStyle.Standard;
        browse.UseVisualStyleBackColor = true;
        browse.Anchor = AnchorStyles.None;
        browse.Margin = new Padding(0);

        var btnHost = new Panel
        {
            Dock = DockStyle.Fill,
            Margin = new Padding(0, 2, 0, 2),
        };
        btnHost.Controls.Add(browse);
        btnHost.Resize += (_, _) =>
        {
            browse.Left = Math.Max(0, (btnHost.ClientSize.Width - browse.Width) / 2);
            browse.Top = Math.Max(0, (btnHost.ClientSize.Height - browse.Height) / 2);
        };
        return btnHost;
    }

    private Control BuildButtonRow()
    {
        // 横向均匀排布：内容自适应宽度，按钮之间留间距，整体居中
        var row = new FlowLayoutPanel
        {
            Dock = DockStyle.Fill,
            FlowDirection = FlowDirection.LeftToRight,
            WrapContents = false,
            AutoSize = false,
            Padding = new Padding(0, 6, 0, 2),
            Margin = new Padding(0),
        };

        ConfigureActionButton(_btnStart, "启动服务");
        ConfigureActionButton(_btnStop, "停止服务");
        ConfigureActionButton(_btnOpen, "打开管理页");
        ConfigureActionButton(_btnClearLog, "清空日志");

        row.Controls.AddRange([_btnStart, _btnStop, _btnOpen, _btnClearLog]);
        row.Resize += (_, _) => CenterActionButtons(row);
        row.Layout += (_, _) => CenterActionButtons(row);
        return row;
    }

    private static void ConfigureActionButton(Button btn, string text)
    {
        btn.Text = text;
        btn.AutoSize = true;
        btn.AutoSizeMode = AutoSizeMode.GrowAndShrink;
        btn.FlatStyle = FlatStyle.Standard;
        btn.UseVisualStyleBackColor = true;
        btn.Margin = new Padding(10, 2, 10, 2);
        btn.Padding = new Padding(14, 4, 14, 4);
        btn.MinimumSize = new Size(0, 32);
    }

    private static void CenterActionButtons(FlowLayoutPanel row)
    {
        if (row.Controls.Count == 0) return;
        var totalWidth = 0;
        foreach (Control c in row.Controls)
        {
            totalWidth += c.Width + c.Margin.Horizontal;
        }
        var left = Math.Max(0, (row.ClientSize.Width - totalWidth) / 2);
        row.Padding = new Padding(left, row.Padding.Top, 0, row.Padding.Bottom);
    }

    private Control BuildLogGroup()
    {
        var box = new GroupBox
        {
            Text = "运行日志",
            Dock = DockStyle.Fill,
            Padding = new Padding(10, 8, 10, 10),
            Margin = new Padding(0, 4, 0, 0),
        };

        _log.ReadOnly = true;
        _log.DetectUrls = false;
        _log.Dock = DockStyle.Fill;
        _log.WordWrap = true;
        _log.BackColor = SystemColors.Window;
        _log.ForeColor = SystemColors.WindowText;
        _log.Font = new Font("Consolas", 9F);
        _log.BorderStyle = BorderStyle.FixedSingle;
        _log.ScrollBars = RichTextBoxScrollBars.Vertical;
        _log.HideSelection = false;

        box.Controls.Add(_log);
        return box;
    }

    private void BrowseExe()
    {
        using var dlg = new OpenFileDialog
        {
            Filter = "Executable|*.exe|All files|*.*",
            Title = "选择 clash2sbox.exe",
        };
        if (!string.IsNullOrWhiteSpace(_exePath.Text))
        {
            dlg.InitialDirectory = Path.GetDirectoryName(_exePath.Text);
            dlg.FileName = Path.GetFileName(_exePath.Text);
        }
        if (dlg.ShowDialog(this) == DialogResult.OK)
        {
            _exePath.Text = dlg.FileName;
        }
    }

    private void BrowseData()
    {
        using var dlg = new FolderBrowserDialog
        {
            Description = "选择数据目录（存放 sqlite）",
            UseDescriptionForTitle = true,
        };
        if (!string.IsNullOrWhiteSpace(_dataDir.Text) && Directory.Exists(_dataDir.Text))
        {
            dlg.SelectedPath = _dataDir.Text;
        }
        if (dlg.ShowDialog(this) == DialogResult.OK)
        {
            _dataDir.Text = dlg.SelectedPath;
        }
    }

    private void PersistSettings()
    {
        _settings.ExePath = _exePath.Text.Trim();
        _settings.Port = (int)_port.Value;
        _settings.DataDir = _dataDir.Text.Trim();
        _settings.AllowLan = _allowLan.Checked;
        _settings.Save();
    }

    private int CurrentPort() => (int)_port.Value;

    private string ListenArg() => $"127.0.0.1:{CurrentPort()}";

    private string BaseUrl() => $"http://127.0.0.1:{CurrentPort()}";

    private void SetConfigEnabled(bool enabled)
    {
        _exePath.Enabled = enabled;
        _port.Enabled = enabled;
        _allowLan.Enabled = enabled;
        _dataDir.Enabled = enabled;
        _btnBrowseExe.Enabled = enabled;
        _btnBrowseData.Enabled = enabled;
    }

    private async Task StartServiceAsync()
    {
        PersistSettings();
        if (IsProcessAlive() || await IsHealthyAsync())
        {
            AppendLog(LogKind.Info, "服务已在运行，无需重复启动");
            await RefreshStatusAsync(fromTimer: false);
            return;
        }

        var exe = _exePath.Text.Trim();
        if (!File.Exists(exe))
        {
            MessageBox.Show(this, $"找不到服务程序：\n{exe}", "clash2sbox", MessageBoxButtons.OK, MessageBoxIcon.Error);
            AppendLog(LogKind.Fail, "找不到服务程序：" + exe);
            return;
        }

        var dataDir = _dataDir.Text.Trim();
        Directory.CreateDirectory(dataDir);
        var listen = ListenArg();
        var args = $"--listen {listen} --data \"{dataDir}\"";
        if (_allowLan.Checked)
        {
            args += " --allow-lan";
        }

        var psi = new ProcessStartInfo
        {
            FileName = exe,
            Arguments = args,
            WorkingDirectory = Path.GetDirectoryName(exe)!,
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            StandardOutputEncoding = Encoding.UTF8,
            StandardErrorEncoding = Encoding.UTF8,
        };

        try
        {
            _job ??= new KillOnCloseJob();
            _process = new Process { StartInfo = psi, EnableRaisingEvents = true };
            _process.OutputDataReceived += (_, e) =>
            {
                if (!string.IsNullOrEmpty(e.Data)) AppendLog(ClassifyProcessLine(e.Data), e.Data);
            };
            _process.ErrorDataReceived += (_, e) =>
            {
                if (!string.IsNullOrEmpty(e.Data)) AppendLog(ClassifyProcessLine(e.Data), e.Data);
            };
            _process.Exited += (_, _) =>
            {
                _ownedByUs = false;
                if (IsHandleCreated && !IsDisposed && !_closing)
                {
                    BeginInvoke(() =>
                    {
                        AppendLog(LogKind.Warn, "服务进程已退出");
                        _ = RefreshStatusAsync(fromTimer: false);
                    });
                }
            };

            if (!_process.Start())
            {
                throw new InvalidOperationException("无法启动进程");
            }
            _ownedByUs = true;
            if (!_job.TryAssign(_process))
            {
                AppendLog(LogKind.Warn, "未能加入 Job（关闭启动器时仍会尝试停止服务）");
            }
            _process.BeginOutputReadLine();
            _process.BeginErrorReadLine();
            AppendLog(LogKind.Success, $"已启动子进程 PID {_process.Id} · {listen} · data={dataDir}");
        }
        catch (Exception ex)
        {
            MessageBox.Show(this, "启动失败：\n" + ex.Message, "clash2sbox", MessageBoxButtons.OK, MessageBoxIcon.Error);
            AppendLog(LogKind.Fail, "启动失败：" + ex.Message);
            StopOwnedService(quiet: true);
        }

        await Task.Delay(700);
        await RefreshStatusAsync(fromTimer: false);
    }

    private void StopService()
    {
        try
        {
            if (_ownedByUs && IsProcessAlive())
            {
                AppendLog(LogKind.Info, $"正在停止子进程 PID {_process!.Id}…");
                StopOwnedService(quiet: false);
            }
            else
            {
                var procs = Process.GetProcessesByName("clash2sbox");
                if (procs.Length == 0)
                {
                    AppendLog(LogKind.Info, "没有发现可停止的服务进程");
                }
                foreach (var p in procs)
                {
                    try
                    {
                        AppendLog(LogKind.Info, $"正在停止 PID {p.Id}…");
                        p.Kill(entireProcessTree: true);
                        p.WaitForExit(4000);
                        AppendLog(LogKind.Success, $"已停止 PID {p.Id}");
                    }
                    catch (Exception ex)
                    {
                        AppendLog(LogKind.Fail, "停止失败：" + ex.Message);
                    }
                    finally
                    {
                        p.Dispose();
                    }
                }
                DetachProcess();
            }
        }
        catch (Exception ex)
        {
            MessageBox.Show(this, "停止失败：\n" + ex.Message, "clash2sbox", MessageBoxButtons.OK, MessageBoxIcon.Warning);
            AppendLog(LogKind.Fail, "停止失败：" + ex.Message);
        }

        if (!_closing)
        {
            _ = RefreshStatusAsync(fromTimer: false);
        }
    }

    private void StopOwnedService(bool quiet)
    {
        if (!_ownedByUs || _process == null)
        {
            DetachProcess();
            return;
        }

        try
        {
            if (!_process.HasExited)
            {
                if (!quiet) AppendLog(LogKind.Info, $"正在停止 PID {_process.Id}…");
                _process.Kill(entireProcessTree: true);
                _process.WaitForExit(4000);
                if (!quiet) AppendLog(LogKind.Success, "服务已停止");
            }
        }
        catch (Exception ex)
        {
            if (!quiet) AppendLog(LogKind.Fail, "停止失败：" + ex.Message);
        }
        finally
        {
            _ownedByUs = false;
            DetachProcess();
        }
    }

    private void OpenWeb()
    {
        PersistSettings();
        var url = BaseUrl().TrimEnd('/') + "/";
        try
        {
            Process.Start(new ProcessStartInfo { FileName = url, UseShellExecute = true });
            AppendLog(LogKind.Success, "已打开管理页 " + url);
        }
        catch (Exception ex)
        {
            MessageBox.Show(this, "无法打开浏览器：\n" + ex.Message, "clash2sbox", MessageBoxButtons.OK, MessageBoxIcon.Warning);
            AppendLog(LogKind.Fail, "打开管理页失败：" + ex.Message);
        }
    }

    private void NoteExternalProcess()
    {
        if (IsProcessAlive()) return;
        try
        {
            var procs = Process.GetProcessesByName("clash2sbox");
            if (procs.Length == 0) return;
            AppendLog(LogKind.Info, $"检测到外部 clash2sbox 进程 PID {procs[0].Id}（非本启动器子进程，关闭启动器不会自动停止）");
            foreach (var p in procs) p.Dispose();
        }
        catch { }
    }

    private bool IsProcessAlive()
    {
        try { return _ownedByUs && _process is { HasExited: false }; }
        catch { return false; }
    }

    private static bool AnyClash2SboxProcess()
    {
        try
        {
            var procs = Process.GetProcessesByName("clash2sbox");
            var n = procs.Length;
            foreach (var p in procs) p.Dispose();
            return n > 0;
        }
        catch { return false; }
    }

    private void DetachProcess()
    {
        _ownedByUs = false;
        if (_process == null) return;
        try { _process.Dispose(); } catch { }
        _process = null;
    }

    private async Task<bool> IsHealthyAsync()
    {
        if (_closing) return false;
        using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(2));
        try
        {
            using var resp = await _http.GetAsync(BaseUrl().TrimEnd('/') + "/api/health", cts.Token);
            return resp.IsSuccessStatusCode;
        }
        catch (OperationCanceledException) { return false; }
        catch { return false; }
    }

    private async Task RefreshStatusAsync(bool fromTimer)
    {
        if (IsDisposed || _closing || _refreshing) return;
        if (!await _pollLock.WaitAsync(0)) return;

        _refreshing = true;
        try
        {
            var ownedAlive = IsProcessAlive();
            var externalAlive = !ownedAlive && AnyClash2SboxProcess();
            var alive = ownedAlive || externalAlive;
            var healthy = false;
            var version = "";
            var healthNote = alive ? "等待 HTTP 就绪" : "已停止";
            var healthKey = alive ? "waiting" : "stopped";

            // Skip HTTP probe when nothing is running — avoids noisy connection failures / system sounds.
            if (alive || !fromTimer)
            {
                using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(2));
                try
                {
                    using var resp = await _http.GetAsync(BaseUrl().TrimEnd('/') + "/api/health", cts.Token);
                    if (resp.IsSuccessStatusCode)
                    {
                        healthy = true;
                        healthKey = "ok";
                        healthNote = "健康检查通过";
                        var body = await resp.Content.ReadAsStringAsync(cts.Token);
                        try
                        {
                            using var doc = JsonDocument.Parse(body);
                            if (doc.RootElement.TryGetProperty("version", out var v))
                                version = v.GetString() ?? "";
                            if (doc.RootElement.TryGetProperty("uptime", out var u))
                                healthNote += " · uptime " + (u.GetString() ?? "");
                        }
                        catch { }
                    }
                    else
                    {
                        healthKey = "http-" + (int)resp.StatusCode;
                        healthNote = $"HTTP {(int)resp.StatusCode}";
                    }
                }
                catch (ObjectDisposedException)
                {
                    return;
                }
                catch (OperationCanceledException)
                {
                    healthKey = "timeout";
                    healthNote = alive ? "健康检查超时（进程仍在）" : "健康检查超时";
                }
                catch (HttpRequestException)
                {
                    healthKey = "conn";
                    healthNote = alive ? "暂时无法连接（进程仍在）" : "无法连接";
                }
                catch (Exception ex)
                {
                    healthKey = "err-" + ex.GetType().Name;
                    healthNote = "检查失败：" + ex.GetType().Name;
                }
            }

            if (IsDisposed || _closing) return;

            void ApplyUi()
            {
                if (healthy)
                {
                    _statusText.Text = string.IsNullOrEmpty(version) ? "运行中" : $"运行中 · v{version}";
                    _statusText.ForeColor = Color.DarkGreen;
                }
                else if (alive)
                {
                    _statusText.Text = ownedAlive ? "子进程在线 · 等待就绪" : "外部进程在线 · 等待就绪";
                    _statusText.ForeColor = Color.DarkOrange;
                }
                else
                {
                    _statusText.Text = "已停止";
                    _statusText.ForeColor = Color.Firebrick;
                }

                var pid = ownedAlive
                    ? $"PID {_process!.Id}"
                    : (externalAlive ? "外部进程" : "无进程");
                _metaText.Text = $"{pid}  ·  端口 {CurrentPort()}  ·  {healthNote}";

                var running = healthy || alive;
                _btnStart.Enabled = !running;
                _btnStop.Enabled = running;
                SetConfigEnabled(!running);
            }

            if (InvokeRequired) BeginInvoke(ApplyUi); else ApplyUi();

            // Log only on state key change — ignore volatile uptime text to avoid spam/beeps.
            if (fromTimer && !string.Equals(_lastHealthKey, healthKey, StringComparison.Ordinal))
            {
                if (healthy) AppendLog(LogKind.Success, healthNote);
                else if (alive) AppendLog(LogKind.Warn, healthNote);
                else AppendLog(LogKind.Info, healthNote);
            }
            _lastHealthKey = healthKey;
        }
        finally
        {
            _refreshing = false;
            try { _pollLock.Release(); } catch (ObjectDisposedException) { }
        }
    }

    private static LogKind ClassifyProcessLine(string line)
    {
        if (line.Contains("FATAL", StringComparison.OrdinalIgnoreCase) ||
            line.Contains("failed", StringComparison.OrdinalIgnoreCase) ||
            line.Contains("bind:", StringComparison.OrdinalIgnoreCase))
        {
            return LogKind.Fail;
        }
        if (line.Contains("WARN", StringComparison.OrdinalIgnoreCase) ||
            line.Contains("warning", StringComparison.OrdinalIgnoreCase))
        {
            return LogKind.Warn;
        }
        if (line.Contains("listening on", StringComparison.OrdinalIgnoreCase) ||
            line.Contains("-> 200", StringComparison.Ordinal) ||
            line.Contains("shutting down", StringComparison.OrdinalIgnoreCase))
        {
            return LogKind.Success;
        }
        return LogKind.Info;
    }

    private void AppendLog(LogKind kind, string message)
    {
        var marker = kind switch
        {
            LogKind.Success => "[+]",
            LogKind.Fail => "[-]",
            LogKind.Warn => "[!]",
            _ => "[*]",
        };
        var color = kind switch
        {
            LogKind.Success => Color.FromArgb(21, 128, 61),   // green
            LogKind.Fail => Color.FromArgb(185, 28, 28),      // red
            LogKind.Warn => Color.FromArgb(180, 83, 9),       // orange
            _ => Color.FromArgb(29, 78, 216),                 // blue
        };

        var timePart = $"[{DateTime.Now:HH:mm:ss}] ";
        var body = $"{marker} {message}";

        void Write()
        {
            lock (_logSync)
            {
                _logLines++;
                if (_logLines > 500 && _log.TextLength > 0)
                {
                    var keepFrom = Math.Max(0, _log.TextLength / 2);
                    _log.Select(0, keepFrom);
                    _log.SelectedText = "";
                    _logLines = Math.Max(1, _log.Lines.Length);
                }

                if (_log.TextLength > 0)
                {
                    _log.SelectionStart = _log.TextLength;
                    _log.SelectionLength = 0;
                    _log.SelectionColor = SystemColors.WindowText;
                    _log.AppendText(Environment.NewLine);
                }

                _log.SelectionStart = _log.TextLength;
                _log.SelectionLength = 0;
                _log.SelectionColor = SystemColors.GrayText;
                _log.AppendText(timePart);

                _log.SelectionColor = color;
                _log.AppendText(body);

                _log.SelectionColor = SystemColors.WindowText;
                _log.ScrollToCaret();
            }
        }

        if (InvokeRequired)
        {
            try { BeginInvoke(Write); } catch { }
        }
        else
        {
            Write();
        }
    }
}
