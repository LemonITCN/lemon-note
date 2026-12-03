using System.Windows;

namespace LemonNote;

/// <summary>
/// 非文本块（原子块）的视图：公式、图、图表、思维导图、白板、图片、文件、书签、子页面、内嵌数据库……
/// 编辑器按块类型创建；块 JSON 被远端改动、撤销等替换时调 Update；用户在视图里改了内容就调 BlockContext.Commit 交回新的节点 JSON
/// （编辑器负责进撤销栈、提交块操作）。视图释放时必须 Dispose：解除事件、停定时器、释放 Scene 与位图（§14.8）。
/// </summary>
internal interface IAtomBlockView : IDisposable
{
    FrameworkElement Element { get; }
    /// <summary>块 JSON 换了（远端、撤销）：按新内容重画，保持视图里的临时状态（例如正在编辑的源码框）</summary>
    void Update(JObj node);
    void SetEditable(bool editable);
}

/// <summary>块视图拿到的上下文</summary>
internal sealed class BlockContext
{
    public string Ws = "";
    public string PageId = "";
    public string SpaceId = "";
    public bool Editable;
    /// <summary>内容宽度（逻辑像素）：708 或全宽时的可用宽度</summary>
    public double Width = Theme.ContentWidth;
    /// <summary>交回这个节点的新 JSON（整节点替换，attrs.id 保持不变）</summary>
    public Action<JObj> Commit = _ => { };
    /// <summary>所在页面（打开链接、上传、评论等需要页面的地方用；离屏渲染时为 null）</summary>
    public PageView? Page;
    /// <summary>位图缓存的所有者：页面关闭时一起释放（ImageLoader.ReleaseOwner）</summary>
    public object BitmapOwner = ImageLoader.Shared;
}

/// <summary>
/// 智能体引用（§14.4：从页面树拖入、选中文字「添加到聊天」）：拖放数据格式与引用 JSON 结构
/// {kind: page|database|row|selection|file, id, title, icon?, page_id?, block_ids?, text?}，与网页版 lib/chatRefs.ts 一致。
/// </summary>
internal static class AgentRefs
{
    public const string Format = "LemonNote.AgentRef";
}
