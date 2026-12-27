using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private (string Label, ReleaseUpdate? Release) _update = ("update.check", null);

    private async Task CheckUpdate()
    {
        if (_update.Label == "update.checking") return;
        _update = ("update.checking", null);
        Refresh();
        var release = await _backend.CheckUpdate(_lifetime.Token);
        if (_lifetime.IsCancellationRequested) return;
        if (release == null) _ = Task.Run(() => Utils.Diagnostics.Log("update-failed"));
        _update = (release is { Update: null } ? "update.current" : "update.retry", release);
        Refresh();
    }

    private Element AppHeader()
    {
        var updateButton = _update.Release is
            { Update: { Url: { IsAbsoluteUri: true, Scheme: "https", Host: "github.com" } url } update } release
            ? Button(L.Text("update.available"),
                async () => await ShowUpdate(release.LatestVersion, update.Notes, url)).AccentButton()
            : Button(L.Text(_update.Label), async () => await CheckUpdate()).IsEnabled(_update.Label != "update.checking");
        var languages = L.Languages.ToArray();
        var picker = ComboBox(languages.Select(l => l.Name).ToArray(),
            Array.FindIndex(languages, l => l.Locale == L.CurrentLocale), i =>
            {
                if (i >= 0 && i < languages.Length) L.SetLanguage(languages[i].Locale);
            }).AutomationName(L.Text("app.language")).Width(150);
        return Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            VStack(4, TextBlock(L.Text("app.title")).FontSize(28).SemiBold(),
                TextBlock(L.Text("app.subtitle")).TextWrapping().Opacity(.7)),
            HStack(8, updateButton,
                Button(L.Text("issue.open"), async () => await ShowIssue()).IsEnabled(!_state.Busy),
                Button(L.Text("about.open"), async () => await ShowDisclaimer(false)), picker)
                .Grid(column: 1).VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center));
    }
}
