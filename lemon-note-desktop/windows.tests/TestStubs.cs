namespace LemonNote;

/// <summary>测试里替代界面的文案表（JSON 解析错误的消息用到）：直接返回键名</summary>
internal static class L
{
    public static string T(string key, params object?[] kv) => key;
}
