using System.Globalization;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace UI.Utils;

internal static class Diagnostics
{
    internal static readonly string LogDirectory = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "genshin-cleaner", "logs");
    private static readonly Lock WriteLock = new();

    internal static void Log(string name, int? error = null)
    {
        var now = DateTimeOffset.Now;
        try
        {
            lock (WriteLock)
            {
                Directory.CreateDirectory(LogDirectory);
                var path = Path.Combine(LogDirectory, now.ToString("'ui-'yyyy-MM-dd'.jsonl'", CultureInfo.InvariantCulture));
                if (!File.Exists(path))
                {
                    foreach (var file in Directory.EnumerateFiles(LogDirectory, "ui-????-??-??.jsonl"))
                        if (DateOnly.TryParseExact(Path.GetFileNameWithoutExtension(file).AsSpan(3), "yyyy-MM-dd",
                                CultureInfo.InvariantCulture, DateTimeStyles.None, out var date) &&
                            date < DateOnly.FromDateTime(now.Date).AddDays(-6))
                            File.Delete(file);
                }
                var entry = new JsonObject
                {
                    ["timestamp"] = now.UtcDateTime,
                    ["level"] = error.HasValue || name is "backend-missing" or "update-failed" or "github-failed"
                        ? "ERROR" : "INFO",
                    ["source"] = "ui",
                    ["message"] = "ui_event",
                    ["action"] = name
                };
                if (error.HasValue) entry["error"] = error.Value;
                File.AppendAllText(path, entry.ToJsonString() + "\n");
            }
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException) { }
    }

    internal static string[] RecentEvents()
    {
        var events = new List<(DateTimeOffset Time, string Line)>();
        var today = DateTime.Today;
        for (var day = 0; day < 7 && events.Count < 16; day++)
        foreach (var source in new[] { "ui", "backend" })
        {
            var date = today.AddDays(-day).ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
            var path = Path.Combine(LogDirectory, $"{source}-{date}.jsonl");
            if (!File.Exists(path)) continue;
            try
            {
                using var stream = File.Open(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
                var end = stream.Length;
                stream.Position = Math.Max(0, end - 16384);
                var bytes = new byte[end - stream.Position];
                var count = stream.ReadAtLeast(bytes, bytes.Length, throwOnEndOfStream: false);
                foreach (var range in bytes.AsSpan(0, count).Split((byte)'\n'))
                {
                    var line = bytes.AsMemory()[range];
                    if (line.IsEmpty) continue;
                    try
                    {
                        using var document = JsonDocument.Parse(line);
                        var root = document.RootElement;
                        if (root.ValueKind == JsonValueKind.Object &&
                            root.TryGetProperty("timestamp", out var time) && time.ValueKind == JsonValueKind.String &&
                            time.TryGetDateTimeOffset(out var timestamp))
                            events.Add((timestamp, System.Text.Encoding.UTF8.GetString(line.Span).TrimEnd('\r')));
                    }
                    catch (JsonException) { }
                }
            }
            catch (Exception ex) when (ex is IOException or UnauthorizedAccessException) { }
        }
        return events.OrderByDescending(e => e.Time).Take(16).Select(e => e.Line).ToArray();
    }
}
