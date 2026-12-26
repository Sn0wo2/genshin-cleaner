using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;

namespace UI;

public static class ProtocolData
{
    internal static Result? ParseResult(string json)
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
        var rules = From(data, "rules", ProtocolJson.Default.ListRuleDto);
        if (rules is not null && data.TryGetProperty("stage", out var stage) && stage.GetString() == "link-scan")
            rules = [new RuleDto("linkedMissing", null, rules.SelectMany(rule => rule.Targets ?? []).ToList())];
        return rules?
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

    internal sealed record InstallDto(string? Root);

    internal sealed record TargetDto(string? Path, long? SizeBytes);

    internal sealed record RuleDto(string? Id, string[]? Params, List<TargetDto>? Targets);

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
[JsonSerializable(typeof(List<ProtocolData.InstallDto>))]
[JsonSerializable(typeof(List<ProtocolData.RuleDto>))]
[JsonSerializable(typeof(ProtocolData.Failure[]))]
[JsonSerializable(typeof(ProtocolData.DeleteOutcome))]
internal sealed partial class ProtocolJson : JsonSerializerContext
{
}

internal sealed record ReleaseUpdate(string LatestVersion, ReleaseDetails? Update);

internal sealed record ReleaseDetails(string Notes, Uri? Url);

internal sealed record SelectionDto(string[]? Keep);

internal sealed record ResultDto(
    [property: JsonRequired] int Status,
    [property: JsonRequired] string? Msg,
    JsonElement Data);

public sealed record InstallInfo(string Root);
