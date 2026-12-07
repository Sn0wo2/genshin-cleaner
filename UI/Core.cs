using System.ComponentModel;
using System.Diagnostics;
using System.Globalization;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;
using CliWrap;
using Microsoft.UI.Xaml;

namespace UI;

public static class L
{
    private const string FallbackLocale = "en-US";
    private static readonly Dictionary<string, Dictionary<string, string>> _packs = new();
    private static readonly List<Language> _languages = [];
    private static Dictionary<string, string> _current = [];
    private static CultureInfo? _culture;

    static L()
    {
        var dir = Path.Combine(AppContext.BaseDirectory, "Assets", "Locales");
        if (Directory.Exists(dir))
            foreach (var file in Directory.EnumerateFiles(dir, "*.json"))
                try
                {
                    using var doc = JsonDocument.Parse(File.ReadAllText(file));
                    var root = doc.RootElement;
                    if (root.ValueKind != JsonValueKind.Object ||
                        !root.TryGetProperty("locale", out var localeEl) ||
                        localeEl.GetString() is not { } locale ||
                        _packs.ContainsKey(locale))
                        continue;

                    var strings = new Dictionary<string, string>();
                    if (root.TryGetProperty("strings", out var stringsEl) &&
                        stringsEl.ValueKind == JsonValueKind.Object)
                        foreach (var property in stringsEl.EnumerateObject())
                            if (property.Value.ValueKind == JsonValueKind.String)
                                strings[property.Name] = property.Value.GetString()!;

                    _packs.Add(locale, strings);
                    _languages.Add(new Language(locale,
                        root.TryGetProperty("name", out var nameEl) && nameEl.ValueKind == JsonValueKind.String
                            ? nameEl.GetString()!
                            : locale));
                }
                catch
                {
                }

        try
        {
            using var doc = JsonDocument.Parse(File.ReadAllText(SettingsPath()));
            if (doc.RootElement.ValueKind == JsonValueKind.Object)
            {
                if (doc.RootElement.TryGetProperty("disclaimerAccepted", out var acceptedEl) &&
                    acceptedEl.ValueKind == JsonValueKind.True)
                    DisclaimerAccepted = true;

                if (doc.RootElement.TryGetProperty("language", out var languageEl) &&
                    languageEl.ValueKind == JsonValueKind.String &&
                    languageEl.GetString() is { } saved &&
                    _packs.TryGetValue(saved, out var savedPack))
                {
                    CurrentLocale = saved;
                    _current = savedPack;
                    return;
                }
            }
        }
        catch
        {
        }

        var system = CultureInfo.CurrentUICulture.Name;
        var languagePrefix = system.Split('-')[0] + "-";
        CurrentLocale = _packs.ContainsKey(system)
            ? system
            : _languages.FirstOrDefault(l =>
                  l.Locale.StartsWith(languagePrefix, StringComparison.OrdinalIgnoreCase))?.Locale ??
              (_packs.ContainsKey(FallbackLocale)
                  ? FallbackLocale
                  : _languages.FirstOrDefault()?.Locale ?? FallbackLocale);
        if (_packs.TryGetValue(CurrentLocale, out var pack)) _current = pack;
    }

    public static string CurrentLocale { get; private set; } = FallbackLocale;
    public static bool DisclaimerAccepted { get; private set; }
    public static IReadOnlyList<Language> Languages { get; } = _languages;

    public static event EventHandler? LanguageChanged;

    public static void SetLanguage(string locale)
    {
        if (locale == CurrentLocale || !_packs.TryGetValue(locale, out var pack)) return;

        _current = pack;
        CurrentLocale = locale;
        _culture = null;
        SaveSettings();

        LanguageChanged?.Invoke(null, EventArgs.Empty);
        Loc.Instance.Refresh();
    }

    public static void AcceptDisclaimer()
    {
        if (DisclaimerAccepted) return;

        DisclaimerAccepted = true;
        SaveSettings();
    }

    private static void SaveSettings()
    {
        try
        {
            Directory.CreateDirectory(Path.GetDirectoryName(SettingsPath())!);
            File.WriteAllText(SettingsPath(),
                JsonSerializer.Serialize(new SettingsDto(CurrentLocale, DisclaimerAccepted), ProtocolJson.Default.SettingsDto));
        }
        catch
        {
        }
    }

    // The settings folder follows the kebab-case product name; migrate the
    // legacy GenshinCleaner folder on first read.
    private static string SettingsPath()
    {
        var appData = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
        var path = Path.Combine(appData, "genshin-cleaner", "settings.json");

        if (!File.Exists(path))
        {
            var legacy = Path.Combine(appData, "GenshinCleaner", "settings.json");
            if (File.Exists(legacy))
            {
                Directory.CreateDirectory(Path.GetDirectoryName(path)!);
                File.Copy(legacy, path);
                Directory.Delete(Path.GetDirectoryName(legacy)!, recursive: true);
            }
        }

        return path;
    }

    private static string? Lookup(string key)
    {
        if (_current.TryGetValue(key, out var value)) return value;
        return _packs.TryGetValue(FallbackLocale, out var fallback) && fallback.TryGetValue(key, out var text)
            ? text
            : null;
    }

    public static string Text(string key) => Lookup(key) ?? key;

    public static string Format(string key, params object?[] args)
    {
        var text = Text(key);
        return args.Length == 0 ? text : string.Format(_culture ??= Utils.GetCulture(CurrentLocale), text, args);
    }

    public static string Rule(string id, string kind, params object?[] args)
    {
        if (Lookup($"rules.{id}.{kind}") is not { } text)
            return kind == "note" ? "" : id;
        return args.Length == 0 ? text : string.Format(_culture ??= Utils.GetCulture(CurrentLocale), text, args);
    }

    public sealed record Language(string Locale, string Name);
}

public sealed class Loc : INotifyPropertyChanged
{
    public static Loc Instance { get; } = new();

    public string this[string key] => L.Text(key);

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void Refresh()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(string.Empty));
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs("Item[]"));
    }
}

public sealed record Progress(string Msg, int FilesDone = 0, int FilesTotal = 0, long BytesDone = 0,
    long BytesTotal = 0);

public sealed record Result(int Status, string Msg, JsonElement Data)
{
    public bool Ok => Status is 200;
    public bool Partial => Status is 202;
    public bool Succeeded => Ok || Partial;
}

public sealed class Backend(string exePath)
{
    private const int RequestId = 1;
    private const int ErrorCancelled = 1223;

    public Task<Result> List(string? root = null, IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Run("list", root, null, null, progress, ct);
    }

    public Task<Result> DryRun(string? root, IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Run("dry", root, null, null, progress, ct);
    }

    internal Task<Result> DryRun(string root, IProgress<Progress> progress, bool stubs)
    {
        return stubs ? Run("stubs", root, null, null, progress, default) : DryRun(root, progress);
    }

    internal Task<Result> Linked(string root, IProgress<Progress>? progress = null)
    {
        return Run("linked", root, null, null, progress, default);
    }

    public Task<Result> Act(string action, string root, IEnumerable<string> files, string? linkDir = null,
        IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Run(action, root, new SelectionDto(files), linkDir, progress, ct);
    }

    private static string EncodeRequest(string action, string? root, SelectionDto? selection, string? linkDir)
    {
        var request = new JsonRpcRequestDto("2.0", RequestId, "run",
            new RequestDto(1, action, root, selection, linkDir));

        // The backend reads line-delimited JSON; without the trailing
        // newline its channel splitter would trim the closing brace.
        return JsonSerializer.Serialize(request, ProtocolJson.Default.JsonRpcRequestDto) + "\n";
    }

    private async Task<Result> Run(string action, string? root, SelectionDto? selection, string? linkDir,
        IProgress<Progress>? progress, CancellationToken ct)
    {
        DirectoryInfo? temp = null;
        const int stderrLimit = 40;
        var stderrTail = new Queue<string>(stderrLimit);

        try
        {
            temp = Directory.CreateDirectory(
                Path.Combine(Path.GetTempPath(), "genshin-cleaner-" + Path.GetRandomFileName()));
            var req = Path.Combine(temp.FullName, "request.json");
            var res = Path.Combine(temp.FullName, "result.json");
            await File.WriteAllTextAsync(req, EncodeRequest(action, root, selection, linkDir), ct);

            var exit = await Cli.Wrap(exePath)
                .WithArguments(new[] { "--request", req, "--result", res })
                .WithStandardErrorPipe(PipeTarget.ToDelegate(line =>
                {
                    // Backend progress lines drive the UI progress bar; they
                    // never belong in the stderr tail shown on failure.
                    if (line.StartsWith("@progress ", StringComparison.Ordinal))
                    {
                        try
                        {
                            var p = JsonSerializer.Deserialize(line["@progress ".Length..],
                                ProtocolJson.Default.Progress);
                            if (p is not null) progress?.Report(p);
                        }
                        catch
                        {
                        }

                        return;
                    }

                    if (stderrTail.Count == stderrLimit) stderrTail.Dequeue();
                    stderrTail.Enqueue(line);
                }, Encoding.UTF8))
                .WithValidation(CommandResultValidation.None)
                .ExecuteAsync(ct);

            if (File.Exists(res) &&
                ProtocolData.ReadResult(await File.ReadAllTextAsync(res, ct)) is { } result)
                return result;

            var tail = string.Join("\n", stderrTail);
            if (tail.Length > 4000) tail = "…\n" + tail[^4000..];

            return new Result(500,
                $"backend {action} failed: exit code {exit.ExitCode}" +
                (tail.Length > 0 ? $"\n--- stderr ---\n{tail}" : ""), default);
        }
        catch (Exception ex)
        {
            return new Result(500, $"backend {action} failed to launch: {exePath}\n{ex}", default);
        }
        finally
        {
            if (temp is not null) try { temp.Delete(recursive: true); } catch { }
        }
    }

    public async Task<Result?> ElevatedAct(string action, string root, IEnumerable<string> files, string? linkDir = null)
    {
        DirectoryInfo? temp = null;
        try
        {
            temp = Directory.CreateDirectory(
                Path.Combine(Path.GetTempPath(), "genshin-cleaner-" + Path.GetRandomFileName()));
            var req = Path.Combine(temp.FullName, "request.json");
            var res = Path.Combine(temp.FullName, "result.json");
            await File.WriteAllTextAsync(req, EncodeRequest(action, root, new SelectionDto(files), linkDir));

            var arguments = new ProcessStartInfo
            {
                FileName = exePath,
                Verb = "runas",
                UseShellExecute = true,
                WindowStyle = ProcessWindowStyle.Hidden,
                ArgumentList = { "--request", req, "--result", res }
            };

            using var process = Process.Start(arguments);
            if (process is null) return new Result(500, "failed to start elevated backend", default);
            await process.WaitForExitAsync();

            // Any result the backend managed to serialize is authoritative,
            // including failure statuses; the fallback is only for a missing
            // or unparseable response file.
            if (File.Exists(res) && ProtocolData.ReadResult(await File.ReadAllTextAsync(res)) is { } result)
                return result;

            return new Result(500,
                $"elevated backend {action} failed: exit code {process.ExitCode}, " +
                (File.Exists(res) ? "invalid result file" : "missing result file") +
                $"\nrequest: {req}\nresult: {res}",
                default);
        }
        catch (Win32Exception ex) when (ex.NativeErrorCode == ErrorCancelled)
        {
            return null;
        }
        finally
        {
            if (temp is not null) try { temp.Delete(recursive: true); } catch { }
        }
    }
}

public static class ProtocolData
{
    internal static Result? ReadResult(string line)
    {
        try
        {
            using var doc = JsonDocument.Parse(line);
            var env = doc.RootElement;
            if (env.ValueKind != JsonValueKind.Object ||
                !env.TryGetProperty("jsonrpc", out var version) ||
                version.GetString() != "2.0" ||
                !env.TryGetProperty("id", out var id) ||
                id.ValueKind != JsonValueKind.Number ||
                id.GetInt32() != 1)
                return null;

            if (env.TryGetProperty("error", out var error) && error.ValueKind == JsonValueKind.Object)
            {
                var message = error.TryGetProperty("message", out var messageElement)
                    ? messageElement.GetString() ?? "backend error"
                    : "backend error";

                return new Result(500, message, default);
            }

            if (!env.TryGetProperty("result", out var result) || result.ValueKind != JsonValueKind.Object ||
                !result.TryGetProperty("status", out var statusElement) ||
                statusElement.ValueKind != JsonValueKind.Number ||
                !statusElement.TryGetInt32(out var status) ||
                !result.TryGetProperty("msg", out var msgElement) ||
                msgElement.ValueKind != JsonValueKind.String)
                return null;

            return new Result(status, msgElement.GetString() ?? "",
                result.TryGetProperty("data", out var data) && data.ValueKind == JsonValueKind.Object
                    ? data.Clone()
                    : default);
        }
        catch (JsonException)
        {
            return null;
        }
    }

    public static List<InstallInfo> InstallsFrom(JsonElement data)
    {
        return From(data, "genshins", ProtocolJson.Default.ListInstallDto)?
            .Where(g => g.Root is not null)
            .Select(g => new InstallInfo(g.Root!))
            .ToList() ?? [];
    }

    public static Failure[] FailedFrom(JsonElement data)
    {
        return From(data, "failed", ProtocolJson.Default.FailureArray) ?? [];
    }

    public static List<RuleGroup> RuleGroups(JsonElement data)
    {
        return From(data, "rules", ProtocolJson.Default.ListRuleDto)?
            .Select(r => new RuleGroup
            {
                Id = r.Id ?? "",
                Params = r.Params ?? [],
                Files = (r.Targets ?? [])
                    .Where(t => t.Path is not null)
                    .Select(t => new FileItem { Path = t.Path!, Size = t.SizeBytes ?? 0 })
                    .ToList()
            })
            .Where(g => g.Files.Count > 0)
            .ToList() ?? [];
    }

    public static DeleteOutcome? DeleteFrom(JsonElement data)
    {
        return From(data, null, ProtocolJson.Default.DeleteOutcome);
    }

    private static T? From<T>(JsonElement data, string? property, JsonTypeInfo<T> type) where T : class
    {
        if (property is not null &&
            (data.ValueKind != JsonValueKind.Object || !data.TryGetProperty(property, out data)))
            return null;
        if (data.ValueKind is JsonValueKind.Undefined or JsonValueKind.Null) return null;

        try
        {
            return data.Deserialize(type);
        }
        catch (JsonException)
        {
            return null;
        }
    }

    internal sealed record InstallDto(string? Root);

    internal sealed record TargetDto(string? Path, long? SizeBytes);

    internal sealed record RuleDto(string? Id, string[]? Params, List<TargetDto>? Targets);

    public sealed record Failure(string? Path, string Reason);

    public sealed record DeleteOutcome(long DoneItems, long FreedBytes, Failure[] Failed);
}

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.CamelCase)]
[JsonSerializable(typeof(SettingsDto))]
[JsonSerializable(typeof(SelectionDto))]
[JsonSerializable(typeof(JsonRpcRequestDto))]
[JsonSerializable(typeof(Progress))]
[JsonSerializable(typeof(List<ProtocolData.InstallDto>))]
[JsonSerializable(typeof(List<ProtocolData.RuleDto>))]
[JsonSerializable(typeof(ProtocolData.Failure[]))]
[JsonSerializable(typeof(ProtocolData.DeleteOutcome))]
internal sealed partial class ProtocolJson : JsonSerializerContext
{
}

internal sealed record SettingsDto(string Language, bool DisclaimerAccepted);

internal sealed record SelectionDto(IEnumerable<string>? Keep);

internal sealed record RequestDto(int V, string Action, string? Root, SelectionDto? Selection, string? LinkDir);

internal sealed record JsonRpcRequestDto(string Jsonrpc, int Id, string Method, RequestDto Params);

public sealed record InstallInfo(string Root);

public sealed class RuleGroup : INotifyPropertyChanged
{
    private readonly List<FileItem> _files = [];
    private bool _updating;

    public required string Id { get; init; }
    public string[] Params { get; init; } = [];

    public required List<FileItem> Files
    {
        get => _files;
        init
        {
            _files = value;
            foreach (var f in value)
                f.PropertyChanged += (_, e) =>
                {
                    if (!_updating && e.PropertyName == nameof(FileItem.Selected))
                        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
                };
        }
    }

    public bool? Selected
    {
        get => Files.All(f => f.Selected) ? true : Files.Any(f => f.Selected) ? null : false;
        set
        {
            if (value is not { } selected) return;
            _updating = true;
            foreach (var f in Files) f.Selected = selected;
            _updating = false;
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
        }
    }

    public string Title => L.Rule(Id, "title");
    public string Note => L.Rule(Id, "note", Params);
    public Visibility NoteVisibility => Note.Length > 0 ? Visibility.Visible : Visibility.Collapsed;

    public string Summary => L.Format("rules.groupSummary", Files.Count,
        Utils.FormatBytes(Files.Sum(f => f.Size)));

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void RefreshTexts()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(string.Empty));
    }
}

public sealed class FileItem : INotifyPropertyChanged
{
    private bool _selected;
    public required string Path { get; init; }
    public long Size { get; init; }

    public bool Selected
    {
        get => _selected;
        set
        {
            if (_selected == value) return;
            _selected = value;
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
        }
    }

    public string SizeText => Utils.FormatBytes(Size);
    public string TooltipText => L.Format("rules.fileTooltip", Path, SizeText, Size.ToString("N0"));

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void RefreshTexts()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(TooltipText)));
    }
}

public sealed class CleanerState
{
    public bool Busy { get; set; }

    public List<InstallInfo> Installs { get; set; } = [];
    public string? Selected { get; set; }
    public List<RuleGroup> Rules { get; set; } = [];

    public IEnumerable<FileItem> SelectedFiles => Rules.SelectMany(r => r.Files).Where(f => f.Selected);
    public bool HasSelection => SelectedFiles.Any();
    public int SelectedCount => SelectedFiles.Count();
    public long SelectedBytes => SelectedFiles.Sum(f => f.Size);
}
