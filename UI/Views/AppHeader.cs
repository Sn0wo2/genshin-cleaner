using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private bool _checkingUpdate;
    private ReleaseUpdate? _release;
    private bool _checkedUpdate;

    private async Task CheckUpdate()
    {
        if (_checkingUpdate) return;
        _checkingUpdate = true;
        Refresh();
        try
        {
            _release = await _backend.CheckUpdate();
        }
        catch (Exception)
        {
            _release = null;
        }
        finally
        {
            if (_release == null) _ = Task.Run(() => Utils.Diagnostics.Log("update-failed"));
            _checkedUpdate = true;
            _checkingUpdate = false;
            Refresh();
        }
    }

    private Element AppHeader()
    {
        var actions = new List<Element>();
        if (_release is { Update: { Url: { Scheme: "https", Host: "github.com" } url } update } release)
            actions.Add(Button(L.Text("update.available"),
                async () => await ShowUpdate(release.LatestVersion, update.Notes, url)).AccentButton());
        else
        {
            var label = _checkingUpdate ? "update.checking" : !_checkedUpdate ? "update.check"
                : _release is { Update: null } ? "update.current" : "update.retry";
            actions.Add(Button(L.Text(label), async () => await CheckUpdate()).IsEnabled(!_checkingUpdate));
        }
        actions.Add(Button(L.Text("issue.open"), async () => await ShowIssue()).IsEnabled(!_state.Busy));
        actions.Add(Button(L.Text("about.open"), async () => await ShowDisclaimer(false)));
        var languages = L.Languages.ToArray();
        actions.Add(ComboBox(languages.Select(l => l.Name).ToArray(),
            Array.FindIndex(languages, l => l.Locale == L.CurrentLocale), i =>
            {
                if (i >= 0 && i < languages.Length && languages[i].Locale != L.CurrentLocale)
                    L.SetLanguage(languages[i].Locale);
            }).Width(150));
        return Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            VStack(4, TextBlock(L.Text("app.title")).FontSize(28).SemiBold(),
                TextBlock(L.Text("app.subtitle")).TextWrapping().Opacity(.7)),
            HStack(8, actions.ToArray()).Grid(column: 1).VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center));
    }
}
