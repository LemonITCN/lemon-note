// 占位（模块：重内容与可视编辑：公式、Mermaid、Graphviz、图表、思维导图、白板、图谱）。真正的实现完成后删除本文件。
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;

namespace LemonNote;

internal static class VisualBlocks
{
    /// <summary>mathBlock / mermaid / graphviz / chart / mindmap / whiteboard 的块视图；不认识的类型返回 null</summary>
    public static IAtomBlockView? Create(string type, JObj node, BlockContext ctx) => null;
}

internal static class InlineMath
{
    /// <summary>行内公式的显示（放进 InlineUIContainer）</summary>
    public static FrameworkElement Create(string latex, double fontSize, Brush color) => new TextBlock { Text = latex };
}

internal sealed class GraphTab : Border, ITabView
{
    public GraphTab(Workbench wb, TabState t) { }
    public FrameworkElement Element => this;
    public void Save(TabState state) { }
    public void FocusContent() { }
    public void Dispose() { }
}

internal sealed class LocalGraphView : Border, IDisposable
{
    public LocalGraphView(string ws, string pageId) { }
    public void Dispose() { }
}
