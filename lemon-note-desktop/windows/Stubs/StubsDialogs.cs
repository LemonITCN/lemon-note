// 占位（模块：页面对话框、工作区与登录、同步、文件预览、搜索、书签）。真正的实现完成后删除本文件。
using System.Windows;
using System.Windows.Controls;

namespace LemonNote;

internal static class LoginDialog { public static void Show(string ws) { } }
internal static class SearchDialog { public static void Show(string? query = null) { } }
internal static class SyncIssuesDialog { public static void Show(string ws) { } }
internal static class SyncActions { public static Task SyncNow(string ws) => Task.CompletedTask; }
internal static class Tasks { public static void OnTask(JObj p) { } public static void Watch(string ws, string task, string kind) { } }
internal static class FileActions { public static Task OpenExternal(string ws, string fileId, string target) => Task.CompletedTask; }

internal static class WorkspaceActions
{
    public static Task OpenVault(string path, bool create) => Task.CompletedTask;
    public static Task OpenFileArg(string path) => Task.CompletedTask;
    public static Task PickAndOpenVault() => Task.CompletedTask;
    public static Task PickAndCreateVault() => Task.CompletedTask;
    public static Task ImportObsidian() => Task.CompletedTask;
    public static Task AddServer() => Task.CompletedTask;
    public static Task Host(string ws) => Task.CompletedTask;
    public static Task Unhost(string ws) => Task.CompletedTask;
    public static Task Remove(string ws) => Task.CompletedTask;
    public static Task Logout(string ws) => Task.CompletedTask;
}

internal static class Bookmarks
{
    public static Task RenameGroup(WsStore s, JObj group) => Task.CompletedTask;
    public static Task DeleteGroup(WsStore s, JObj group) => Task.CompletedTask;
    public static List<MenuSpec?> ItemMenu(WsStore s, JObj item) => new();
}

internal sealed class FilePreviewTab : Border, ITabView
{
    public FilePreviewTab(Workbench wb, TabState t) { }
    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() { }
    public void Dispose() { }
}
