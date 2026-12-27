using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;

namespace UI;

public static class ProtocolData
{
    internal static Result? ParseResult(ReadOnlySpan<byte> json)
    {
        try
        {
            return JsonSerializer.Deserialize(json, ProtocolJson.Default.ResultDto) is { Msg: not null } result
                ? new Result(result.Status, result.Msg,
                    result.Data.ValueKind == JsonValueKind.Object ? result.Data : default)
                : null;
        }
        catch (JsonException)
        {
            return null;
        }
    }

    public static List<InstallInfo> InstallsFrom(JsonElement data)
    {
        var installs = From(data, "genshins", ProtocolJson.Default.ListInstallInfo) ?? [];
        installs.RemoveAll(i => i?.Root is null);
        return installs;
    }

    public static Failure[] FailedFrom(JsonElement data) =>
        From(data, "failed", ProtocolJson.Default.FailureArray) ?? [];

    public static List<RuleGroup> RuleGroups(JsonElement data)
    {
        if (From(data, "rules", ProtocolJson.Default.ListRuleDto) is not { Count: > 0 } rules) return [];
        var linked = data.TryGetProperty("stage", out var stage) &&
                     stage.ValueKind == JsonValueKind.String && stage.ValueEquals("link-scan"u8);
        var groups = new List<RuleGroup>(linked ? 1 : rules.Count);
        List<FileItem>? missing = linked ? [] : null;
        foreach (var rule in rules)
        {
            if (rule.Targets is not { Count: > 0 } targets) continue;
            var files = missing ?? new List<FileItem>(targets.Count);
            foreach (var target in targets)
                if (target.Path is { } path)
                    files.Add(new FileItem { Path = path, Size = target.SizeBytes ?? 0 });

            if (!linked && files.Count > 0)
                groups.Add(new RuleGroup { Id = rule.Id ?? "", Params = rule.Params ?? [], Files = files });
        }
        if (missing is { Count: > 0 })
            groups.Add(new RuleGroup { Id = "linkedMissing", Files = missing });
        return groups;
    }

    public static DeleteOutcome? DeleteFrom(JsonElement data) =>
        From(data, null, ProtocolJson.Default.DeleteOutcome);

    internal static T? From<T>(JsonElement data, string? property, JsonTypeInfo<T> type) where T : class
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

    internal readonly record struct TargetDto(string? Path, long? SizeBytes);

    internal readonly record struct RuleDto(string? Id, string[]? Params, List<TargetDto>? Targets);

    public sealed record Failure(string? Path, string Reason);

    public sealed record ManifestReport(int Found, int Parsed, int Changed, int Verified, int Stubs, int Matched, string[]? Problems, string[]? Revisions, bool PermissionDenied)
    {
        public override string ToString()
        {
            var text = L.Format("manifest.report", Parsed, Found, Changed, Verified, Matched, Stubs);
            if (Found == 0) text += "\n" + L.Text("manifest.none");
            if (Revisions is { Length: > 0 }) text += "\n\n" + string.Join("\n", Revisions);
            if (Problems is { Length: > 0 })
                text += "\n\n" + L.Format("manifest.warnings", Problems.Length) + "\n" + string.Join("\n", Problems.Take(25));
            return text;
        }
    }

    public sealed record DeleteOutcome(long DoneItems, long FreedBytes, Failure[] Failed)
    {
        public ManifestReport? Manifests { get; init; }
    }
}

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.CamelCase)]
[JsonSerializable(typeof(SelectionDto))]
[JsonSerializable(typeof(Progress))]
[JsonSerializable(typeof(ReleaseUpdate))]
[JsonSerializable(typeof(ResultDto))]
[JsonSerializable(typeof(List<InstallInfo>))]
[JsonSerializable(typeof(List<ProtocolData.RuleDto>))]
[JsonSerializable(typeof(ProtocolData.Failure[]))]
[JsonSerializable(typeof(ProtocolData.DeleteOutcome))]
internal sealed partial class ProtocolJson : JsonSerializerContext;

internal sealed record ReleaseUpdate(string LatestVersion, ReleaseDetails? Update);

internal sealed record ReleaseDetails(string? Notes, Uri? Url);

internal sealed record SelectionDto(string[] Keep);

internal sealed record ResultDto(
    [property: JsonRequired] int Status,
    [property: JsonRequired] string? Msg,
    JsonElement Data);

public sealed record InstallInfo(string Root);
