namespace UI.Utils;

internal static class DisplayFormat
{
    private static readonly string[] ByteUnits = ["B", "KB", "MB", "GB", "TB"];

    internal static string Failures(ProtocolData.Failure[] failures)
    {
        if (failures.Length == 0) return "";
        var lines = failures.Take(5).Select(f => f.Path is null ? f.Reason : f.Path + ": " + f.Reason);
        return "\n" + string.Join("\n", lines) + (failures.Length > 5 ? "\n…" : "");
    }

    internal static string Bytes(long bytes)
    {
        var unit = 0;
        var value = (double)bytes;
        while (value >= 1024 && unit < ByteUnits.Length - 1)
        {
            value /= 1024;
            unit++;
        }

        return $"{value:0.#} {ByteUnits[unit]}";
    }
}
