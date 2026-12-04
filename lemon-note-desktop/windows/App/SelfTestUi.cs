using System.Diagnostics;
using System.IO;
using System.Text;
using System.Windows;

namespace LemonNote;

/// <summary>
/// 界面自测（docs/desktop.md §17、§14.8）：LemonNote.exe --selftest-ui &lt;输出目录&gt; [--vault &lt;测试仓库&gt;] [--rounds 50] [--switches 20] [--lang zh-CN|en]。
/// 用输出目录下的临时客户端数据目录启动真实核心，打开测试仓库（不给 --vault 时新建一个带几十个页面的临时仓库），主窗口放到屏幕外显示（不打扰用户），然后：
///   1. 遍历页面：逐个在同一个标签里打开，等载入完成，记录出错的页面；
///   2. 打开 / 关闭同一个最大的页面 rounds 次（新标签打开再关闭）；
///   3. 切换工作区 switches 次（有第二个工作区时来回切，没有时新建一个临时仓库）；
///   4. 前后各做一次完整垃圾回收，比较进程私有内存（差 &lt; 10 MB）与资源计数（页面视图、块视图、文本视图、Scene、位图回到起点）。
/// 结果写 &lt;输出目录&gt;/report.json 与 ui.log，退出码 0 = 通过。
/// </summary>
internal static class SelfTestUi
{
    public static int Run(string outDir, string[] args)
    {
        outDir = Path.GetFullPath(outDir);
        Directory.CreateDirectory(outDir);
        Log.FilePath = Path.Combine(outDir, "ui.log");
        var report = new JObj { ["ok"] = false, ["started_at"] = DateTime.Now.ToString("s") };
        var failures = new JArr();
        string? Arg(string n) { var i = Array.IndexOf(args, n); return i >= 0 && i + 1 < args.Length ? args[i + 1] : null; }
        var rounds = int.TryParse(Arg("--rounds"), out var r1) ? r1 : 50;
        var switches = int.TryParse(Arg("--switches"), out var s1) ? s1 : 20;
        var lang = Arg("--lang") ?? L.DefaultLang();
        Ui.Init();
        var app = new Application { ShutdownMode = ShutdownMode.OnExplicitShutdown };
        app.DispatcherUnhandledException += (_, e) =>
        {
            Log.Error("自测中未处理的异常：" + e.Exception);
            failures.Add("unhandled: " + e.Exception.Message);
            e.Handled = true;
        };
        Dialog.Suppress = true;
        AppHost.App = app;
        AppHost.InSelfTest = true;
        LiveObjects.Enabled = true;
        Theme.Apply(null, false);
        Styles.Install(app);
        Core.DataOverride = Path.Combine(outDir, "data");
        AppHost.WireEvents();
        var code = 1;
        try
        {
            if (!Ui.Wait(Core.StartAsync(lang, false), 90000)) throw new Exception("核心启动失败：" + Core.Problem);
            Ui.Wait(AppHost.AfterHello(), 30000);
            var vault = Arg("--vault") ?? MakeVault(Path.Combine(outDir, "vault-a"), 40);
            Ui.Wait(WorkspaceActions.OpenVault(vault, create: !Directory.Exists(Path.Combine(vault, ".lemon"))), 60000);
            var wsA = Workspaces.ActiveId;
            if (wsA.Length == 0) throw new Exception("没有打开测试仓库");
            var w = new MainWindow { Left = -20000, Top = -20000, ShowActivated = false, ShowInTaskbar = false, WindowStartupLocation = WindowStartupLocation.Manual, Width = 1280, Height = 860 };
            w.WindowState = WindowState.Normal;
            w.Show();
            var store = Workspaces.Store(wsA);
            Ui.WaitFor(() => store.Loaded, 60000);
            if (store.LoadError.Length > 0) failures.Add("load: " + store.LoadError);
            Ui.Pump(500);
            var phases = new JArr();
            void Phase(string name)
            {
                var m = Measure();
                phases.Add(Json.O("phase", name, "private_mb", Mb(m.Mem), "gc_heap_mb", Mb(m.Heap), "working_set_mb", Mb(m.WorkingSet),
                    "handles", m.Handles, "gdi", m.Gdi, "user", m.User, "counts", Json.Normalize(m.Counts), "alive", Json.Normalize(m.Alive)));
            }
            Phase("loaded");
            // 1. 遍历页面
            var pages = store.Pages.Values.Where(p => !p.Trashed).Take(300).ToList();
            var opened = 0;
            foreach (var p in pages)
            {
                var errs = Log.ErrorCount;
                w.Workbench.OpenPage(wsA, p.Id);
                var ok = Ui.WaitFor(() => w.Workbench.ActivePage is { } pv && pv.PageId == p.Id && pv.Data != null, 15000);
                Ui.Pump(30);
                if (!ok) failures.Add("open timeout: " + p.Title);
                else opened++;
                foreach (var e in Log.ErrorsSince(errs)) failures.Add(p.Title + ": " + e);
            }
            report["pages_opened"] = opened;
            CloseAllTabs(w);
            Phase("after_traverse");
            // 基准：遍历过一遍（字体、图标、首次 JIT、各页面的元数据都已载入）之后，再测「同一个大页面开关 N 次、切换工作区 M 次」的增长（§14.8 的口径）
            var before = Measure();
            // 2. 同一个大页面打开关闭 rounds 次
            var big = pages.OrderByDescending(p => p.Raw.Int("block_count", p.Title.Length)).FirstOrDefault();
            if (big != null)
            {
                var sw = Stopwatch.StartNew();
                for (var i = 0; i < rounds; i++)
                {
                    w.Workbench.OpenPage(wsA, big.Id, newTab: true);
                    Ui.WaitFor(() => w.Workbench.ActivePage?.Data != null, 15000);
                    Ui.Pump(20);
                    w.Workbench.CloseActive();
                    Ui.Pump(10);
                }
                report["open_close_ms"] = sw.ElapsedMilliseconds;
            }
            Phase("after_open_close");
            // 3. 切换工作区
            var other = Workspaces.Items.FirstOrDefault(x => x.Id != wsA)?.Id;
            if (other == null)
            {
                var vb = MakeVault(Path.Combine(outDir, "vault-b"), 10);
                Ui.Wait(WorkspaceActions.OpenVault(vb, create: true), 60000);
                other = Workspaces.ActiveId != wsA ? Workspaces.ActiveId : Workspaces.Items.FirstOrDefault(x => x.Id != wsA)?.Id;
            }
            if (other != null)
                for (var i = 0; i < switches; i++)
                {
                    Ui.Wait(Workspaces.Activate(i % 2 == 0 ? other : wsA), 30000);
                    Ui.Pump(200);
                }
            Ui.Wait(Workspaces.Activate(wsA), 30000);
            Phase("after_switches");
            // 关掉全部标签，回到起点再测
            CloseAllTabs(w);
            var after = Measure();
            Phase("end");
            report["phases"] = phases;
            report["gc_heap_before_mb"] = Mb(before.Heap);
            report["gc_heap_after_mb"] = Mb(after.Heap);
            report["alive_before"] = Json.Normalize(before.Alive);
            report["alive_after"] = Json.Normalize(after.Alive);
            foreach (var kv in after.Alive)
            {
                before.Alive.TryGetValue(kv.Key, out var b0);
                if (kv.Value > b0) failures.Add($"alive after GC: {kv.Key} +{kv.Value - b0}");
            }
            var memDiff = after.Mem - before.Mem;
            report["memory_before_mb"] = Math.Round(before.Mem / 1048576.0, 1);
            report["memory_after_mb"] = Math.Round(after.Mem / 1048576.0, 1);
            report["memory_diff_mb"] = Math.Round(memDiff / 1048576.0, 1);
            var diff = ResourceCounter.Diff(before.Counts, after.Counts);
            report["resources_before"] = Json.Normalize(before.Counts);
            report["resources_after"] = Json.Normalize(after.Counts);
            report["resource_underflows"] = ResourceCounter.Underflows;
            foreach (var k in new[] { "page_view", "block_view", "text_view", "scene", "bitmap", "tab" })
                if (diff.TryGetValue(k, out var d) && d > 0) failures.Add($"leak: {k} +{d}");
            if (memDiff > 10L * 1024 * 1024) failures.Add($"memory grew {memDiff / 1048576.0:0.0} MB (> 10 MB)");
            if (ResourceCounter.Underflows > 0) failures.Add("resource counter underflow " + ResourceCounter.Underflows);
            report["not_implemented"] = Json.A(Core.NotImplemented.OrderBy(x => x));
            report["missing_strings"] = Json.A(L.Missing.OrderBy(x => x).Take(500));
            report["missing_icons"] = Json.A(IconSet.Missing.OrderBy(x => x));
            report["failures"] = failures;
            report["ok"] = failures.Count == 0;
            code = failures.Count == 0 ? 0 : 1;
            w.Quitting = true;
            Dialog.Suppress = true;
            w.Close();
        }
        catch (Exception e)
        {
            Log.Error("自测出错：" + e);
            failures.Add("error: " + e.Message);
            report["failures"] = failures;
        }
        finally
        {
            report["finished_at"] = DateTime.Now.ToString("s");
            File.WriteAllText(Path.Combine(outDir, "report.json"), Json.Pretty(report), new UTF8Encoding(false));
            // 诊断用：写完报告后再停留一段时间，便于外部工具抓堆快照（--hold 毫秒）
            if (int.TryParse(Arg("--hold"), out var hold) && hold > 0) Ui.Pump(hold);
            try { Core.ShutdownBlocking(); }
            catch { }
        }
        return code;
    }

    /// <summary>关掉全部标签（基准与结束时处于同一状态：只剩一个空的新标签页）</summary>
    private static void CloseAllTabs(MainWindow w)
    {
        foreach (var g in w.Workbench.Groups().ToList()) foreach (var t in g.Tabs.ToList()) w.Workbench.CloseTab(g, t);
        Ui.Pump(500);
    }

    private static double Mb(long b) => Math.Round(b / 1048576.0, 1);

    [System.Runtime.InteropServices.DllImport("user32.dll")]
    private static extern int GetGuiResources(IntPtr process, int flags);

    private static (long Mem, long Heap, long WorkingSet, int Handles, int Gdi, int User, Dictionary<string, long> Counts, Dictionary<string, long> Alive) Measure()
    {
        for (var i = 0; i < 3; i++)
        {
            Ui.Pump(100);
            System.Runtime.GCSettings.LargeObjectHeapCompactionMode = System.Runtime.GCLargeObjectHeapCompactionMode.CompactOnce;
            GC.Collect(GC.MaxGeneration, GCCollectionMode.Forced, true, true);
            GC.WaitForPendingFinalizers();
            GC.Collect(GC.MaxGeneration, GCCollectionMode.Forced, true, true);
        }
        var p = Process.GetCurrentProcess();
        p.Refresh();
        return (p.PrivateMemorySize64, GC.GetTotalMemory(false), p.WorkingSet64, p.HandleCount, GetGuiResources(p.Handle, 0), GetGuiResources(p.Handle, 1),
            ResourceCounter.Snapshot(), LiveObjects.Alive());
    }

    /// <summary>临时测试仓库：几十个页面，含标题、列表、代码、表格、公式、引用的 Markdown 文件（核心读回成页面）</summary>
    private static string MakeVault(string dir, int pages)
    {
        Directory.CreateDirectory(dir);
        var big = new StringBuilder();
        for (var i = 0; i < 400; i++)
        {
            big.AppendLine(i % 25 == 0 ? $"## 第 {i / 25 + 1} 节" : i % 7 == 0 ? $"- 列表项 {i}，带 **加粗** 与 `代码`" : $"这是第 {i} 段测试文字，含 [[页面 1]] 链接与 #标签{i % 5}。");
            big.AppendLine();
            if (i % 50 == 10) big.AppendLine("```go\nfunc main() {\n\tprintln(\"hello\")\n}\n```\n");
            if (i % 60 == 20) big.AppendLine("$$\n\\frac{a}{b} + \\sqrt{x^2}\n$$\n");
            if (i % 70 == 30) big.AppendLine("| A | B |\n|---|---|\n| 1 | 2 |\n");
        }
        File.WriteAllText(Path.Combine(dir, "大页面.md"), big.ToString(), new UTF8Encoding(false));
        for (var i = 1; i <= pages; i++)
            File.WriteAllText(Path.Combine(dir, $"页面 {i}.md"), $"# 页面 {i}\n\n正文 {i}，链接到 [[页面 {(i % pages) + 1}]]。\n\n- [ ] 待办\n- [x] 完成\n\n> 引用\n", new UTF8Encoding(false));
        return dir;
    }
}
