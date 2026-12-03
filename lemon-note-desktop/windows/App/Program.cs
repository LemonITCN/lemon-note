namespace LemonNote;

/// <summary>
/// 入口。
///   LemonNote.exe [文件夹 | 文件 …]          正常运行（单实例；文件夹打开为本地仓库）
///   LemonNote.exe --open-vault &lt;文件夹&gt;     任务栏跳转列表的「最近仓库」
///   LemonNote.exe --open-page &lt;工作区&gt; &lt;页面&gt;   任务栏跳转列表的「最近页面」
///   LemonNote.exe --daily                     打开今天的日记
///   LemonNote.exe --data &lt;目录&gt;             用指定的客户端数据目录（开发、自测）
///   LemonNote.exe --selftest-ui &lt;输出目录&gt; [--vault &lt;测试仓库&gt;] [--rounds 50]
///                                             界面自测（docs/desktop.md §17、§14.8）：自动打开测试仓库、遍历页面、打开关闭标签、
///                                             切换工作区，输出资源计数与内存，判定内存要求，写 report.json
///   --after &lt;pid&gt;                           重启时先等旧进程退出
/// 环境变量 LEMON_NOTE_CORE 指定核心程序路径（默认同目录的 lemon-note-core.exe）。
/// </summary>
internal static class Program
{
    [STAThread]
    private static int Main(string[] args)
    {
        var selftest = Array.IndexOf(args, "--selftest-ui");
        if (selftest >= 0)
        {
            var dir = selftest + 1 < args.Length && !args[selftest + 1].StartsWith("--", StringComparison.Ordinal) ? args[selftest + 1] : "selftest-ui";
            return SelfTestUi.Run(dir, args);
        }
        return AppHost.Run(args);
    }
}
