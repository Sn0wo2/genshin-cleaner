using System.ComponentModel;
using System.Diagnostics;
using System.Text;
using System.Text.Json;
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

    internal async Task<ReleaseUpdate?> CheckUpdate(CancellationToken ct)
    {
        var result = await Run("check-update", null, null, ct);
        return result.Ok ? ProtocolData.From(result.Data, null, ProtocolJson.Default.ReleaseUpdate) : null;
    }

    public Task<Result> List(string? root = null, IProgress<Progress>? progress = null, CancellationToken ct = default) =>
        Run("list", root, progress, ct);

    public Task<Result> DryRun(string? root, IProgress<Progress>? progress = null, CancellationToken ct = default) =>
        Run("dry", root, progress, ct);

    public Task<Result> Act(string action, string root, IEnumerable<string> files, string? linkDir = null,
        IProgress<Progress>? progress = null, CancellationToken ct = default) =>
        Run(action, root, progress, ct, new SelectionDto(files.ToArray()), linkDir);

    public async Task<Result?> ElevatedAct(string action, string root, IEnumerable<string> files, string? linkDir = null)
    {
        try
        {
            return await Run(action, root, null, default, new SelectionDto(files.ToArray()), linkDir, elevated: true);
        }
        catch (Win32Exception ex) when (ex.NativeErrorCode == ErrorCancelled)
        {
            return null;
        }
    }

    internal async Task<Result> Run(string action, string? root, IProgress<Progress>? progress,
        CancellationToken ct, SelectionDto? selection = null, string? linkDir = null, bool elevated = false)
    {
        DirectoryInfo? temp = null;

        try
        {
            var args = new List<string> { action, "--json", "--log-format", "json" };
            if (!string.IsNullOrEmpty(root)) args.AddRange((string[])["--root", root]);
            if (!string.IsNullOrEmpty(linkDir)) args.AddRange((string[])["--link-dir", linkDir]);
            if (selection is not null)
            {
                temp = Directory.CreateTempSubdirectory("genshin-cleaner-");
                var selectionPath = Path.Combine(temp.FullName, "selection.json");
                await using (var stream = File.Create(selectionPath))
                    await JsonSerializer.SerializeAsync(stream, selection, ProtocolJson.Default.SelectionDto, ct)
                        .ConfigureAwait(false);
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
                await process.WaitForExitAsync().ConfigureAwait(false);

                var exists = File.Exists(output);
                if (exists && ProtocolData.ParseResult(await File.ReadAllBytesAsync(output).ConfigureAwait(false)) is { } parsed)
                    return parsed;

                return new Result(500, $"elevated backend {action} failed: exit code {process.ExitCode}, " +
                    (exists ? "invalid result file" : "missing result file"), default);
            }

            const int stderrLimit = 40;
            var stderrTail = new Queue<string>(stderrLimit);
            using var stdout = new MemoryStream();
            using var command = Cli.Wrap(exePath)
                .WithArguments(args)
                .WithStandardOutputPipe(PipeTarget.ToStream(stdout))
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
                        catch (JsonException) { }

                        return;
                    }

                    if (stderrTail.Count == stderrLimit) stderrTail.Dequeue();
                    stderrTail.Enqueue(line);
                }, Encoding.UTF8))
                .WithValidation(CommandResultValidation.None)
                .ExecuteAsync(ct);
            var exit = await command.ConfigureAwait(false);

            if (ProtocolData.ParseResult(stdout.GetBuffer().AsSpan(0, (int)stdout.Length)) is { } result) return result;

            foreach (var line in stderrTail.Reverse())
                if (line.AsSpan().TrimStart().StartsWith("{") &&
                    ProtocolData.ParseResult(Encoding.UTF8.GetBytes(line)) is { } structured)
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
            try { temp?.Delete(recursive: true); }
            catch (Exception ex) when (ex is IOException or UnauthorizedAccessException) { }
        }
    }
}
