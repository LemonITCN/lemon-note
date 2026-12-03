// 占位（模块：页面对话框、工作区与登录、同步、文件预览、搜索、书签）。真正的实现完成后删除本文件。
using System.Windows;
using System.Windows.Controls;

namespace LemonNote;

internal static class ShareDialog { public static void Show(string ws, string pageId) { } }
internal static class HistoryDialog { public static void Show(string ws, string pageId, Action onRestored) { } }
internal static class ExportDialog { public static void Show(string ws, string pageId) { } }
internal static class ImportDialog { public static void Show(string ws, string? parentId) { } }
internal static class TrashDialog { public static void Show(string ws, string spaceId) { } }
internal static class InboxPopup { public static void Show(FrameworkElement anchor, string ws) { } }
internal static class NewSpaceDialog { public static void Show(string ws) { } }
internal static class MovePageDialog { public static void Show(string ws, string pageId) { } }
internal static class IconPicker { public static void Show(FrameworkElement anchor, string ws, Action<string> picked) { } }
internal static class CoverPicker { public static void Show(FrameworkElement anchor, string ws, string pageId, Action<string> picked) { } }
internal static class LoginDialog { public static void Show(string ws) { } }
internal static class SearchDialog { public static void Show(string? query = null) { } }
internal static class SyncIssuesDialog { public static void Show(string ws) { } }
internal static class SyncActions { public static Task SyncNow(string ws) => Task.CompletedTask; }
internal static class Tasks { public static void OnTask(JObj p) { } }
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

/// <summary>评论面板（段落批注与页面讨论），放在右侧面板的「评论」页</summary>
internal sealed class CommentsPanel : Border, IDisposable
{
    public CommentsPanel(string ws, string pageId, PageView? page) { }
    public void StartDraft(JObj draft) { }
    public void Reveal(string threadId) { }
    public void Dispose() { }
}

/// <summary>普通页面的属性（§13.1）</summary>
internal sealed class PagePropertiesView : Border, IDisposable
{
    public PagePropertiesView(string ws, string pageId, JObj props, bool canEdit, Action<JObj> onChange) { }
    public void Update(JObj props) { }
    public void Dispose() { }
}

internal sealed class FilePreviewTab : Border, ITabView
{
    public FilePreviewTab(Workbench wb, TabState t) { }
    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() { }
    public void Dispose() { }
}
