namespace LemonNote;

/// <summary>
/// 分数索引（与服务端 internal/fracidx、网页版 lib/fracidx.ts 同一算法：rocicorp/fractional-indexing），三边共用测试向量。
/// 字符串比较一律按 UTF-16 码元（string.CompareOrdinal），与 JavaScript 的 &lt; 一致。
/// </summary>
internal static class FracIdx
{
    private const string Digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";
    private static readonly string Smallest = "A" + new string('0', 26);

    private static int Cmp(string a, string b) => string.CompareOrdinal(a, b);

    private static string Midpoint(string a, string? b)
    {
        if (b != null && Cmp(a, b) >= 0) throw new ArgumentException("fracidx: a >= b");
        if (a.EndsWith("0", StringComparison.Ordinal) || b != null && b.EndsWith("0", StringComparison.Ordinal)) throw new ArgumentException("fracidx: trailing zero");
        if (b != null)
        {
            var n = 0;
            while ((n < a.Length ? a[n] : '0') == (n < b.Length ? b[n] : '\0') && n < b.Length) n++;
            if (n > 0) return b.Substring(0, n) + Midpoint(a.Length > n ? a.Substring(n) : "", b.Substring(n));
        }
        var digitA = a.Length > 0 ? Digits.IndexOf(a[0]) : 0;
        var digitB = b != null ? Digits.IndexOf(b[0]) : Digits.Length;
        if (digitB - digitA > 1) return Digits[(int)Math.Round(0.5 * (digitA + digitB), MidpointRounding.AwayFromZero)].ToString();
        if (b != null && b.Length > 1) return b.Substring(0, 1);
        return Digits[digitA] + Midpoint(a.Length > 1 ? a.Substring(1) : "", null);
    }

    private static int IntLength(char head)
    {
        if (head >= 'a' && head <= 'z') return head - 'a' + 2;
        if (head >= 'A' && head <= 'Z') return 'Z' - head + 2;
        throw new ArgumentException("fracidx: invalid head");
    }

    private static string IntPart(string key)
    {
        var l = IntLength(key[0]);
        if (l > key.Length) throw new ArgumentException("fracidx: invalid key");
        return key.Substring(0, l);
    }

    public static bool Validate(string key)
    {
        try
        {
            if (string.IsNullOrEmpty(key) || key == Smallest) return false;
            var i = IntPart(key);
            var f = key.Substring(i.Length);
            if (f.EndsWith("0", StringComparison.Ordinal)) return false;
            return key.All(ch => Digits.IndexOf(ch) >= 0);
        }
        catch { return false; }
    }

    private static string? Increment(string x)
    {
        var head = x[0];
        var digs = x.Substring(1).ToCharArray().ToList();
        var carry = true;
        for (var i = digs.Count - 1; carry && i >= 0; i--)
        {
            var d = Digits.IndexOf(digs[i]) + 1;
            if (d == Digits.Length) digs[i] = '0';
            else
            {
                digs[i] = Digits[d];
                carry = false;
            }
        }
        if (carry)
        {
            if (head == 'Z') return "a0";
            if (head == 'z') return null;
            var h = (char)(head + 1);
            if (h > 'a') digs.Add('0');
            else digs.RemoveAt(digs.Count - 1);
            return h + new string(digs.ToArray());
        }
        return head + new string(digs.ToArray());
    }

    private static string? Decrement(string x)
    {
        var head = x[0];
        var digs = x.Substring(1).ToCharArray().ToList();
        var borrow = true;
        for (var i = digs.Count - 1; borrow && i >= 0; i--)
        {
            var d = Digits.IndexOf(digs[i]) - 1;
            if (d == -1) digs[i] = Digits[Digits.Length - 1];
            else
            {
                digs[i] = Digits[d];
                borrow = false;
            }
        }
        if (borrow)
        {
            if (head == 'a') return "Z" + Digits[Digits.Length - 1];
            if (head == 'A') return null;
            var h = (char)(head - 1);
            if (h < 'Z') digs.Add(Digits[Digits.Length - 1]);
            else digs.RemoveAt(digs.Count - 1);
            return h + new string(digs.ToArray());
        }
        return head + new string(digs.ToArray());
    }

    /// <summary>返回严格位于 a 与 b 之间的键；null（或空串）表示开头 / 结尾</summary>
    public static string Between(string? a, string? b)
    {
        if (a == "") a = null;
        if (b == "") b = null;
        if (a != null && b != null && Cmp(a, b) >= 0) throw new ArgumentException("fracidx: a >= b");
        if (a == null)
        {
            if (b == null) return "a0";
            var ib0 = IntPart(b);
            var fb0 = b.Substring(ib0.Length);
            if (ib0 == Smallest) return ib0 + Midpoint("", fb0);
            if (Cmp(ib0, b) < 0) return ib0;
            return Decrement(ib0) ?? throw new ArgumentException("fracidx: cannot decrement");
        }
        if (b == null)
        {
            var ia0 = IntPart(a);
            var fa0 = a.Substring(ia0.Length);
            var inc = Increment(ia0);
            return inc ?? ia0 + Midpoint(fa0, null);
        }
        var ia = IntPart(a);
        var fa = a.Substring(ia.Length);
        var ib = IntPart(b);
        var fb = b.Substring(ib.Length);
        if (ia == ib) return ia + Midpoint(fa, fb);
        var i2 = Increment(ia) ?? throw new ArgumentException("fracidx: cannot increment");
        if (Cmp(i2, b) < 0) return i2;
        return ia + Midpoint(fa, null);
    }

    /// <summary>最长严格递增子序列的下标</summary>
    public static List<int> Lis(IReadOnlyList<string> a)
    {
        var tails = new List<int>();
        var prev = new int[a.Count];
        for (var i = 0; i < a.Count; i++)
        {
            int lo = 0, hi = tails.Count;
            while (lo < hi)
            {
                var mid = (lo + hi) >> 1;
                if (Cmp(a[tails[mid]], a[i]) < 0) lo = mid + 1;
                else hi = mid;
            }
            prev[i] = lo > 0 ? tails[lo - 1] : -1;
            if (lo == tails.Count) tails.Add(i);
            else tails[lo] = i;
        }
        var outp = new List<int>();
        var k = tails.Count > 0 ? tails[tails.Count - 1] : -1;
        while (k >= 0)
        {
            outp.Add(k);
            k = prev[k];
        }
        outp.Reverse();
        return outp;
    }
}
