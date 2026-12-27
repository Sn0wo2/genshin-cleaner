using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private Element InstallPicker()
    {
        var installs = _state.Installs;
        return HStack(8,
            ComboBox(installs.Select(i => i.Root).ToArray(), installs.FindIndex(i => i.Root == _state.Selected), i =>
            {
                if (!_state.Busy && i >= 0 && i < installs.Count) OnGameSelected(installs[i].Root);
            }).AutomationName(L.Text("install.pick")).Width(420).Set(c => c.PlaceholderText = L.Text("install.placeholder")),
            Button(L.Text("install.rescan"), () => OnScanRequested(false)),
            Button(L.Text("install.browse"), () => OnScanRequested(true)));
    }
}
