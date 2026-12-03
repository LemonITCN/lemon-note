// 占位（主线：页面视图与编辑器、右侧面板、快速切换、命令面板、日记、模板、自测）。实现后删除。
using System.Windows;
using System.Windows.Controls;

namespace LemonNote;

internal sealed class PageView : Border, ITabView
{
    public PageView(Workbench wb, TabState t) { Ws = t.Ws; PageId = t.Target; }
    public string Ws { get; }
    public string PageId { get; }
    /// <summary>GET /api/pages/{id} 的结果（还没载入为 null）</summary>
    public JObj? Data => null;
    public bool CanEdit => false;
    public static readonly Observable Current = new();
    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() { }
    public void Dispose() { }
    public void ShowFind(bool replace) { }
    public void ShowHistory() { }
    public void ShowShare() { }
    public void ShowExport() { }
    public void CopyLink() { }
    public void ToggleFlag(string flag) { }
    public void ToggleFavorite() { }
    public void Duplicate() { }
    public void MoveTo() { }
    public void Trash() { }
    public void RevealInExplorer() { }
    public void AddToChat() { }
    /// <summary>滚到某个块并闪一下（大纲、反向链接、评论定位）</summary>
    public void RevealBlock(string blockId) { }
    /// <summary>重新从引擎载入（历史版本恢复后、外部文件改动后）</summary>
    public void Reload() { }
    public static void FlushAll() { }
}

internal sealed class RightPanel : Border
{
    public RightPanel(MainWindow main) { }
    public string CurrentTab => "";
    public void Show(string tab) { }
    public void SetVisible(bool on) { }
}

internal static class PageActions
{
    public static Task NewPage(string? parentId = null, string? spaceId = null, bool newTab = false) => Task.CompletedTask;
    public static void CopyLink(string ws, string pageId) { }
    public static Task Rename(string ws, string pageId) => Task.CompletedTask;
    public static Task Trash(string ws, string pageId) => Task.CompletedTask;
}

internal static class Daily
{
    public static Task OpenToday() => Task.CompletedTask;
    public static Task OpenAdjacent(int delta) => Task.CompletedTask;
    public static Task OpenOnStartIfConfigured() => Task.CompletedTask;
}

internal static class Templates
{
    public static Task InsertIntoActive() => Task.CompletedTask;
    public static Task NewPageFromTemplate() => Task.CompletedTask;
}

internal static class QuickSwitcher { public static void Show() { } }
internal static class CommandPalette { public static void Show() { } }
internal static class SelfTestUi { public static int Run(string d, string[] a) => 0; }
