// 占位（模块：数据库）。真正的实现完成后删除本文件。
using System.Windows;
using System.Windows.Controls;

namespace LemonNote;

/// <summary>数据库视图（七种视图、筛选排序分组、属性与单元格编辑、图表视图）。整页数据库 inline=false；正文里的内嵌数据库块 inline=true。</summary>
internal sealed class DatabaseView : Border, IDisposable
{
    public DatabaseView(string ws, string databaseId, string viewId, bool inline, PageView? host) { }
    public void Dispose() { }
}

/// <summary>数据库行页面标题下方的属性表</summary>
internal sealed class RowProperties : Border, IDisposable
{
    public RowProperties(string ws, JObj pageResponse, bool canEdit, Action onChanged) { }
    public void Dispose() { }
}
