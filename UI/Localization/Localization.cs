using System.ComponentModel;
using System.Globalization;
using System.Text.Json;
using System.Text.Json.Serialization;
using Windows.System.UserProfile;

namespace UI;

public static partial class L
{
    private const string FallbackLocale = "en-US";
    private static readonly Dictionary<string, Dictionary<string, string>> _packs = [];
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
            var settings = doc.RootElement;
            if (settings.ValueKind == JsonValueKind.Object)
            {
                DisclaimerAccepted = settings.TryGetProperty("disclaimerAccepted", out var accepted) &&
                                     accepted.ValueKind == JsonValueKind.True;

                if (settings.TryGetProperty("language", out var language) &&
                    language.ValueKind == JsonValueKind.String &&
                    language.GetString() is { } saved &&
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

        // InvariantGlobalization builds have no per-culture data, so read the user's preferred
        // languages from the OS profile instead of CultureInfo.CurrentUICulture
        var system = GlobalizationPreferences.Languages.Count > 0 ? GlobalizationPreferences.Languages[0] : "";
        var languagePrefix = system.Split('-', 2)[0] + "-";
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
            var path = SettingsPath();
            Directory.CreateDirectory(Path.GetDirectoryName(path)!);
            File.WriteAllText(path, JsonSerializer.Serialize(
                new SettingsDto(CurrentLocale, DisclaimerAccepted), SettingsJson.Default.SettingsDto));
        }
        catch
        {
        }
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

    [WinRT.GeneratedBindableCustomProperty]
    public sealed partial record Language(string Locale, string Name);
}

[WinRT.GeneratedBindableCustomProperty]
public sealed partial class Loc : INotifyPropertyChanged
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

internal sealed record SettingsDto(string Language, bool DisclaimerAccepted);

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.CamelCase)]
[JsonSerializable(typeof(SettingsDto))]
internal sealed partial class SettingsJson : JsonSerializerContext;
