namespace LemonNote;

/// <summary>
/// Windows 时区 id → IANA 名（服务器用 Go 的 time.LoadLocation 认 IANA 名，认不出会退回服务器本地时区）。
/// .NET Framework 没有 TryConvertWindowsIdToIanaId，这里列常用时区；表里没有的按整点偏移给 Etc/GMT±N（注意 Etc 的正负号与 UTC 偏移相反），非整点给空串（服务器用自己的时区）。
/// </summary>
internal static class TimeZones
{
    private static readonly Dictionary<string, string> Map = new(StringComparer.OrdinalIgnoreCase)
    {
        ["China Standard Time"] = "Asia/Shanghai", ["Taipei Standard Time"] = "Asia/Taipei", ["Tokyo Standard Time"] = "Asia/Tokyo",
        ["Korea Standard Time"] = "Asia/Seoul", ["Singapore Standard Time"] = "Asia/Singapore", ["SE Asia Standard Time"] = "Asia/Bangkok",
        ["India Standard Time"] = "Asia/Kolkata", ["Arabian Standard Time"] = "Asia/Dubai", ["Russian Standard Time"] = "Europe/Moscow",
        ["GMT Standard Time"] = "Europe/London", ["W. Europe Standard Time"] = "Europe/Berlin", ["Romance Standard Time"] = "Europe/Paris",
        ["Central Europe Standard Time"] = "Europe/Budapest", ["Central European Standard Time"] = "Europe/Warsaw", ["E. Europe Standard Time"] = "Europe/Chisinau",
        ["FLE Standard Time"] = "Europe/Kiev", ["GTB Standard Time"] = "Europe/Bucharest", ["Turkey Standard Time"] = "Europe/Istanbul",
        ["Eastern Standard Time"] = "America/New_York", ["Central Standard Time"] = "America/Chicago", ["Mountain Standard Time"] = "America/Denver",
        ["US Mountain Standard Time"] = "America/Phoenix", ["Pacific Standard Time"] = "America/Los_Angeles", ["Alaskan Standard Time"] = "America/Anchorage",
        ["Hawaiian Standard Time"] = "Pacific/Honolulu", ["Atlantic Standard Time"] = "America/Halifax", ["E. South America Standard Time"] = "America/Sao_Paulo",
        ["AUS Eastern Standard Time"] = "Australia/Sydney", ["E. Australia Standard Time"] = "Australia/Brisbane", ["W. Australia Standard Time"] = "Australia/Perth",
        ["New Zealand Standard Time"] = "Pacific/Auckland", ["UTC"] = "Etc/UTC", ["Coordinated Universal Time"] = "Etc/UTC",
    };

    /// <summary>本机时区的 IANA 名；给不出时返回空串</summary>
    public static string LocalIana() => ToIana(TimeZones.LocalIana(), TimeZoneInfo.Local.BaseUtcOffset);

    public static string ToIana(string windowsId, TimeSpan baseOffset)
    {
        if (Map.TryGetValue(windowsId, out var iana)) return iana;
        if (windowsId.IndexOf('/') > 0) return windowsId;
        if (baseOffset.Minutes != 0) return "";
        var h = baseOffset.Hours;
        return h == 0 ? "Etc/UTC" : "Etc/GMT" + (h > 0 ? "-" : "+") + Math.Abs(h);
    }
}
