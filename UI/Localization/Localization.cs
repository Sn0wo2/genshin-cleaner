using System.Globalization;
using System.Text.Json;
using System.Text.Json.Serialization;
using Windows.System.UserProfile;

namespace UI;

public static partial class L
{
    private const string FallbackLocale = "en-US";
    private static readonly Dictionary<string, Dictionary<string, string>> _packs = [];
    private static Dictionary<string, string> _current = [];
    private static CultureInfo? _culture;

    static L()
    {
        var languages = new List<Language>();
        Languages = languages;
        var dir = Path.Combine(AppContext.BaseDirectory, "Assets", "Locales");
        if (Directory.Exists(dir))
            foreach (var file in Directory.EnumerateFiles(dir, "*.json"))
                try
                {
                    using var stream = File.OpenRead(file);
                    using var doc = JsonDocument.Parse(stream);
                    var root = doc.RootElement;
                    if (root.ValueKind != JsonValueKind.Object ||
                        !root.TryGetProperty("locale", out var localeEl) ||
                        localeEl.ValueKind != JsonValueKind.String ||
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
                    languages.Add(new Language(locale,
                        root.TryGetProperty("name", out var nameEl) && nameEl.ValueKind == JsonValueKind.String
                            ? nameEl.GetString()!
                            : locale));
                }
                catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or JsonException) { }

        try
        {
            using var stream = File.OpenRead(SettingsPath());
            if (JsonSerializer.Deserialize(stream, SettingsJson.Default.SettingsDto) is { } settings)
            {
                DisclaimerAccepted = settings.DisclaimerAccepted;
                if (settings.Language is { } saved && _packs.TryGetValue(saved, out var savedPack))
                {
                    CurrentLocale = saved;
                    _current = savedPack;
                    return;
                }
            }
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or JsonException) { }

        var system = GlobalizationPreferences.Languages.FirstOrDefault() ?? "";
        var languagePrefix = system.Split('-', 2)[0] + "-";
        CurrentLocale = _packs.ContainsKey(system)
            ? system
            : languages.FirstOrDefault(l =>
                  l.Locale.StartsWith(languagePrefix, StringComparison.OrdinalIgnoreCase))?.Locale ??
              (_packs.ContainsKey(FallbackLocale)
                  ? FallbackLocale
                  : languages.FirstOrDefault()?.Locale ?? FallbackLocale);
        if (_packs.TryGetValue(CurrentLocale, out var pack)) _current = pack;
    }

    public static string CurrentLocale { get; private set; } = FallbackLocale;
    public static bool DisclaimerAccepted { get; private set; }
    public static IReadOnlyList<Language> Languages { get; }

    public static event EventHandler? LanguageChanged;

    public static void SetLanguage(string locale)
    {
        if (locale == CurrentLocale || !_packs.TryGetValue(locale, out var pack)) return;

        _current = pack;
        CurrentLocale = locale;
        _culture = null;
        SaveSettings();

        LanguageChanged?.Invoke(null, EventArgs.Empty);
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
            var path = SettingsPath();
            Directory.CreateDirectory(Path.GetDirectoryName(path)!);
            File.WriteAllText(path, JsonSerializer.Serialize(
                new SettingsDto(CurrentLocale, DisclaimerAccepted), SettingsJson.Default.SettingsDto));
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or JsonException) { }
    }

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
                File.Move(legacy, path);
            }
        }

        return path;
    }

    private static string? Lookup(string key) =>
        _current.GetValueOrDefault(key) ?? _packs.GetValueOrDefault(FallbackLocale)?.GetValueOrDefault(key);

    private static CultureInfo Culture
    {
        get
        {
            if (_culture is not null) return _culture;
            try
            {
                return _culture = CultureInfo.GetCultureInfo(CurrentLocale);
            }
            catch (CultureNotFoundException)
            {
                return _culture = CultureInfo.InvariantCulture;
            }
        }
    }

    public static string Text(string key) => Lookup(key) ?? key;

    public static string Format(string key, params object?[] args)
    {
        var text = Text(key);
        return args.Length == 0 ? text : string.Format(Culture, text, args);
    }

    public static string Rule(string id, string kind, params object?[] args)
    {
        if (Lookup($"rules.{id}.{kind}") is not { } text)
            return kind == "note" ? "" : id;
        return args.Length == 0 ? text : string.Format(Culture, text, args);
    }

    public sealed partial record Language(string Locale, string Name);
}

internal sealed record SettingsDto(string? Language, bool DisclaimerAccepted);

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.CamelCase)]
[JsonSerializable(typeof(SettingsDto))]
internal sealed partial class SettingsJson : JsonSerializerContext;
