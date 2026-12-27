using System.Reflection;
using System.Runtime.InteropServices;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using UI.Utils;
using Microsoft.UI.Xaml.Controls;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private async Task ShowIssue()
    {
        var logs = await Task.Run(Diagnostics.RecentEvents);
        if (_pendingDialog != null || _state.Busy || _lifetime.IsCancellationRequested) return;

        var version = typeof(MainPage).Assembly.GetCustomAttributes<AssemblyMetadataAttribute>()
            .FirstOrDefault(item => item.Key == "BackendVersion")?.Value;
        var environment = $"""
            - Genshin Cleaner {version} ({L.CurrentLocale})
            - Windows {(OperatingSystem.IsWindowsVersionAtLeast(10, 0, 22000) ? "11" : "10")} ({RuntimeInformation.OSArchitecture}) Build {Environment.OSVersion.Version.Build}
            - {RuntimeInformation.FrameworkDescription} ({RuntimeInformation.ProcessArchitecture})
            """;
        var template = L.CurrentLocale == "zh-CN" ? "bug_report_zh.md" : "bug_report.md";
        using var reader = new StreamReader(typeof(MainPage).Assembly.GetManifestResourceStream(template)!);
        var markdown = reader.ReadToEnd().ReplaceLineEndings("\n");
        var body = markdown.Split("\n---\n", 2)[^1].Trim().Split('\n');
        var environmentIndex = Array.FindIndex(body, line => line.StartsWith("<!-- environment:", StringComparison.Ordinal));
        body[environmentIndex] = environment;
        var endpoint = $"https://github.com/Sn0wo2/genshin-cleaner/issues/new?template={template}&body=";
        var heading = $"### {L.Text("issue.recent")}\n\n";
        var prefix = string.Join('\n', body) + "\n\n";
        var remaining = 1900 - endpoint.Length -
            Uri.EscapeDataString(prefix + heading + "```jsonl\n```").Length;
        var events = new System.Text.StringBuilder();
        foreach (var line in logs)
        {
            var length = Uri.EscapeDataString(line + "\n").Length;
            if (length > remaining) continue;
            events.Append(line).Append('\n');
            remaining -= length;
        }
        var section = heading + (events.Length == 0 ? L.Text("issue.empty") : $"```jsonl\n{events}```");
        var draft = prefix + section;
        var content = VStack(12, TextBlock(L.Text("issue.preview")).TextWrapping(),
            MarkdownView.Render($"{environment}\n\n{section}").MaxHeight(280),
            Button(L.Text("issue.logs"), async () =>
            {
                var pending = _pendingDialog;
                try
                {
                    var folder = await Windows.Storage.StorageFolder.GetFolderFromPathAsync(Diagnostics.LogDirectory);
                    if (await Windows.System.Launcher.LaunchFolderAsync(folder)) return;
                }
                catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or COMException) { }
                if (pending is { Task.IsCompleted: false } && pending == _pendingDialog && _dialog is { } dialog)
                    _setDialog(dialog with { Title = L.Text("issue.failedLogs") });
            }));
        if (await ShowAsync(L.Text("issue.open"), content, L.Text("issue.github"), L.Text("dialog.cancel"))
            != ContentDialogResult.Primary) return;

        try
        {
            if (await Windows.System.Launcher.LaunchUriAsync(new Uri(endpoint + Uri.EscapeDataString(draft))))
                return;
        }
        catch (COMException) { }
        _ = Task.Run(() => Diagnostics.Log("github-failed"));
        await ShowInfo(L.Text("issue.open"), L.Text("issue.failed"));
    }
}
