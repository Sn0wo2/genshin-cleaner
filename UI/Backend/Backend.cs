using System.ComponentModel;
using System.Diagnostics;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;
using CliWrap;

namespace UI;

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
    private const int ErrorCancelled = 1223;

    public Task<Result> List(string? root = null, IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Run("list", root, null, null, progress, ct);
    }

    public Task<Result> DryRun(string? root, IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Preview("dry", root, progress, ct);
    }

    internal Task<Result> Preview(string command, string? root, IProgress<Progress>? progress,
        CancellationToken ct = default)
    {
        return Run(command, root, null, null, progress, ct);
    }

    public Task<Result> Act(string action, string root, IEnumerable<string> files, string? linkDir = null,
        IProgress<Progress>? progress = null, CancellationToken ct = default)
    {
        return Run(action, root, new SelectionDto(files.ToArray()), linkDir, progress, ct);
    }

    public async Task<Result?> ElevatedAct(string action, string root, IEnumerable<string> files, string? linkDir = null)
    {
        try
        {
            return await Run(action, root, new SelectionDto(files.ToArray()), linkDir, null, default, elevated: true);
        }
        catch (Win32Exception ex) when (ex.NativeErrorCode == ErrorCancelled)
        {
            return null;
        }
    }

    private async Task<Result> Run(string action, string? root, SelectionDto? selection, string? linkDir,
        IProgress<Progress>? progress, CancellationToken ct, bool elevated = false)
    {
        DirectoryInfo? temp = null;

        try
        {
            var args = new List<string> { action, "--json" };
            if (!string.IsNullOrEmpty(root)) args.AddRange((string[])["--root", root]);
            if (!string.IsNullOrEmpty(linkDir)) args.AddRange((string[])["--link-dir", linkDir]);
            if (selection is not null)
            {
                temp = Directory.CreateTempSubdirectory("genshin-cleaner-");
                var selectionPath = Path.Combine(temp.FullName, "selection.json");
                await using (var stream = File.Create(selectionPath))
                    await JsonSerializer.SerializeAsync(stream, selection, ProtocolJson.Default.SelectionDto, ct);
                args.AddRange((string[])["--selection-file", selectionPath]);
            }

            if (elevated)
            {
                var output = Path.Combine(temp!.FullName, "result.json");
                args.AddRange((string[])["--output", output]);
                var start = new ProcessStartInfo(exePath)
                {
                    Verb = "runas",
                    UseShellExecute = true,
                    WindowStyle = ProcessWindowStyle.Hidden
                };
                foreach (var arg in args) start.ArgumentList.Add(arg);

                using var process = Process.Start(start);
                if (process is null) return new Result(500, "failed to start elevated backend", default);
                await process.WaitForExitAsync();

                var exists = File.Exists(output);
                if (exists && ProtocolData.ParseResult(await File.ReadAllTextAsync(output)) is { } parsed)
                    return parsed;

                return new Result(500, $"elevated backend {action} failed: exit code {process.ExitCode}, " +
                    (exists ? "invalid result file" : "missing result file"), default);
            }

            const int stderrLimit = 40;
            var stderrTail = new Queue<string>(stderrLimit);
            var stdout = new StringBuilder();
            var exit = await Cli.Wrap(exePath)
                .WithArguments(args)
                .WithStandardOutputPipe(PipeTarget.ToStringBuilder(stdout))
                .WithStandardErrorPipe(PipeTarget.ToDelegate(line =>
                {
                    const string progressPrefix = "@progress ";
                    if (line.StartsWith(progressPrefix, StringComparison.Ordinal))
                    {
                        if (progress is null) return;
                        try
                        {
                            var p = JsonSerializer.Deserialize(line.AsSpan(progressPrefix.Length),
                                ProtocolJson.Default.Progress);
                            if (p is not null) progress.Report(p);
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

            if (ProtocolData.ParseResult(stdout.ToString()) is { } result) return result;

            foreach (var line in stderrTail.Reverse())
                if (ProtocolData.ParseResult(line) is { } structured)
                    return structured;

            var tail = string.Join("\n", stderrTail);
            if (tail.Length > 4000) tail = "…\n" + tail[^4000..];

            return new Result(500,
                $"backend {action} failed: exit code {exit.ExitCode}" +
                (tail.Length > 0 ? $"\n--- stderr ---\n{tail}" : ""), default);
        }
        catch (Exception ex) when (!elevated)
        {
            return new Result(500, $"backend {action} failed to launch: {exePath}\n{ex}", default);
        }
        finally
        {
            if (temp is not null) try { temp.Delete(recursive: true); } catch { }
        }
    }
}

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
[JsonSerializable(typeof(SelectionDto))]
[JsonSerializable(typeof(Progress))]
[JsonSerializable(typeof(ResultDto))]
[JsonSerializable(typeof(List<ProtocolData.InstallDto>))]
[JsonSerializable(typeof(List<ProtocolData.RuleDto>))]
[JsonSerializable(typeof(ProtocolData.Failure[]))]
[JsonSerializable(typeof(ProtocolData.DeleteOutcome))]
internal sealed partial class ProtocolJson : JsonSerializerContext
{
}

internal sealed record SelectionDto(string[]? Keep);

internal sealed record ResultDto(
    [property: JsonRequired] int Status,
    [property: JsonRequired] string? Msg,
    JsonElement Data);

[WinRT.GeneratedBindableCustomProperty]
public sealed partial record InstallInfo(string Root);
