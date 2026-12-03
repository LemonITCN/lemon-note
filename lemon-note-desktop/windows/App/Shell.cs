using System.IO;
using System.IO.Pipes;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Windows;
using System.Windows.Controls;
using WinForms = System.Windows.Forms;
using TK = LemonNote.Theme.K;

namespace LemonNote;

/// <summary>
/// 单实例（docs/desktop.md §2.3）：命名互斥量判断是否已有实例；已有时把参数经命名管道交给它（它激活窗口、打开文件）后退出。
/// 管道只允许当前用户访问。--after &lt;pid&gt;：重启程序时先等旧进程退出。
/// </summary>
internal sealed class SingleInstance : IDisposable
{
    private readonly Mutex mutex;
    private readonly string pipeName;
    private volatile bool disposed;
    public event Action<string[]>? Received;

    private static string UserTag => (WindowsIdentity.GetCurrent().User?.Value ?? Environment.UserName).Replace('\\', '_');

    private SingleInstance(Mutex m, string pipe)
    {
        mutex = m;
        pipeName = pipe;
        new Thread(Listen) { IsBackground = true, Name = "lemon-single-instance" }.Start();
    }

    /// <summary>拿到单实例锁返回实例；已有实例时把参数交给它并返回 null</summary>
    public static SingleInstance? Acquire(string[] args)
    {
        var after = Array.IndexOf(args, "--after");
        if (after >= 0 && after + 1 < args.Length && int.TryParse(args[after + 1], out var pid))
        {
            try { System.Diagnostics.Process.GetProcessById(pid).WaitForExit(15000); }
            catch { }
        }
        var tag = UserTag;
        var m = new Mutex(true, @"Local\LemonNoteDesktop-" + tag, out var created);
        var pipe = "LemonNoteDesktop-" + tag;
        if (!created)
        {
            // 旧实例可能正在退出：稍等一下再试一次
            try { created = m.WaitOne(after >= 0 ? 10000 : 0); }
            catch (AbandonedMutexException) { created = true; }
        }
        if (created) return new SingleInstance(m, pipe);
        try
        {
            using var c = new NamedPipeClientStream(".", pipe, PipeDirection.Out);
            c.Connect(3000);
            var data = Encoding.UTF8.GetBytes(Json.Stringify(new JArr(args.Cast<object?>())) + "\n");
            c.Write(data, 0, data.Length);
            c.Flush();
        }
        catch (Exception e) { Log.Error("交给已运行的实例失败：" + e.Message); }
        m.Dispose();
        return null;
    }

    private void Listen()
    {
        while (!disposed)
        {
            try
            {
                var sec = new PipeSecurity();
                var me = WindowsIdentity.GetCurrent().User;
                if (me != null) sec.AddAccessRule(new PipeAccessRule(me, PipeAccessRights.ReadWrite, AccessControlType.Allow));
                using var s = new NamedPipeServerStream(pipeName, PipeDirection.In, 1, PipeTransmissionMode.Byte, PipeOptions.None, 0, 0, sec);
                s.WaitForConnection();
                using var r = new StreamReader(s, Encoding.UTF8);
                var line = r.ReadLine();
                if (line != null && Json.TryParse(line, out var v) && v is JArr a) Received?.Invoke(a.Strs().ToArray());
            }
            catch (Exception e)
            {
                if (disposed) return;
                Log.Error("单实例管道出错：" + e.Message);
                Thread.Sleep(1000);
            }
        }
    }

    public void Dispose()
    {
        disposed = true;
        try { mutex.ReleaseMutex(); }
        catch { }
        mutex.Dispose();
        // 叫醒等连接的线程，让它退出
        try
        {
            using var c = new NamedPipeClientStream(".", pipeName, PipeDirection.Out);
            c.Connect(200);
        }
        catch { }
    }
}

