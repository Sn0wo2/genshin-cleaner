using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private Element StartView() =>
        VStack(8,
            TextBlock(L.Text("scan.title")).FontSize(28).SemiBold().Center(),
            TextBlock(L.Text("scan.subtitle")).TextWrapping().Center().Opacity(.7),
            HStack(8,
                Button(L.Text("scan.action"), () => OnScanRequested(false)).AccentButton(),
                Button(L.Text("install.browse"), () => OnScanRequested(true))).Center().Margin(top: 8),
            TextBlock(_noResults ? L.Text("scan.noneBody") : "").Center(),
            TextBlock(L.Text("scan.hint")).FontSize(12).Center().Opacity(.65)).MaxWidth(480).Center();
}
