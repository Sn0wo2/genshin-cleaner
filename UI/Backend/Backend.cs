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

    internal async Task<ReleaseUpdate?> CheckUpdate()
    {
        var result = await Run("check-update", null, null, null, null, default);
        return result.Ok ? ProtocolData.From(result.Data, null, ProtocolJson.Default.ReleaseUpdate) : null;
    }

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
            var args = new List<string> { action, "--json", "--log-format", "json" };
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
