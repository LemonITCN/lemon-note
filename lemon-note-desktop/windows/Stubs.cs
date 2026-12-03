namespace LemonNote;
internal static class Tasks { public static void OnTask(JObj p) { } }
internal sealed class MainWindow : System.Windows.Window { public static MainWindow? Instance; public Workbench Workbench = new(); public void ShowFromTray() { } public void Quit() { } }
internal sealed class Workbench { public void OpenPage(string ws, string page) { } }
internal static class Daily { public static Task OpenToday() => Task.CompletedTask; }
internal static class WorkspaceActions { public static Task OpenVault(string p, bool create) => Task.CompletedTask; public static Task OpenFileArg(string p) => Task.CompletedTask; }
internal static class QuickSwitcher { public static void Show() { } }
internal static class SelfTestUi { public static int Run(string d, string[] a) => 0; }
