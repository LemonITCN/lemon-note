using System.IO;
using System.Text;

namespace LemonNote;

/// <summary>
/// NDJSON 分帧（§4.1）：把标准输出读到的字节块切成行（UTF-8，去掉行尾 \r，空行跳过）。
/// 一行可能跨多个字节块，多字节字符也可能被切开，所以按字节找 \n 再整行解码。超过上限的行整行丢弃。纯逻辑。
/// </summary>
internal sealed class LineFramer
{
    private readonly MemoryStream line = new(64 * 1024);
    private static readonly UTF8Encoding Utf8 = new(false);
    private bool overflow;
    public long MaxLine = 512L * 1024 * 1024;
    public int Dropped { get; private set; }

    public void Feed(byte[] buf, int count, Action<string> onLine)
    {
        var start = 0;
        for (var i = 0; i < count; i++)
        {
            if (buf[i] != (byte)'\n') continue;
            Append(buf, start, i - start);
            start = i + 1;
            Deliver(onLine);
        }
        if (start < count) Append(buf, start, count - start);
    }

    /// <summary>流结束：最后没有换行的一行也交出去</summary>
    public void Finish(Action<string> onLine)
    {
        if (line.Length > 0 || overflow) Deliver(onLine);
    }

    private void Append(byte[] buf, int offset, int count)
    {
        if (overflow || count == 0) return;
        if (line.Length + count > MaxLine)
        {
            overflow = true;
            line.SetLength(0);
            return;
        }
        line.Write(buf, offset, count);
    }

    private void Deliver(Action<string> onLine)
    {
        if (overflow)
        {
            overflow = false;
            Dropped++;
            line.SetLength(0);
            return;
        }
        var len = (int)line.Length;
        if (len > 0 && line.GetBuffer()[len - 1] == (byte)'\r') len--;
        if (len > 0) onLine(Utf8.GetString(line.GetBuffer(), 0, len));
        line.SetLength(0);
    }
}
