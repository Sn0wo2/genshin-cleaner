using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;
using UI.Utils;

namespace UI;

public sealed partial class MainPage
{
    private Element ReviewView()
    {
        var mode = _state.Mode;
        var clean = mode == PreviewMode.Clean;
        var title = L.Text(clean ? "review.title" : mode.Action + ".previewTitle");
        var refresh = Button(L.Text("review.refresh"), () => _ = RefreshPreview());
        if (_state.Selected == null) return TextBlock(L.Text("install.pick")).Center();
        if (_state.Rules.Count == 0)
            return VStack(8, TextBlock(title).FontSize(20).SemiBold().Center(),
                TextBlock(L.Text(_previewError ?? (clean ? "review.empty" : mode.Action + ".empty"))).TextWrapping(),
                refresh.Center()).Center();

        var summary = _state.SelectionSummary();
        var tools = new List<Element>();
        if (summary.Standard > 0)
        {
            bool? all = summary.SelectedStandard == 0 ? false : summary.SelectedStandard == summary.Standard ? true : null;
            tools.Add(CheckBox(all, selected =>
            {
                foreach (var group in _state.Rules)
                    if (group.CanSelectAll) group.Selected = selected;
                Refresh();
            }, L.Text(summary.Standard != summary.Total ? "review.selectSafe" : "review.selectAll")));
        }
        tools.Add(refresh);
        var header = Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            VStack(4, TextBlock(title).FontSize(20).SemiBold(),
                TextBlock(L.Text(clean ? "review.subtitle" : mode.Action + ".previewSubtitle")).TextWrapping().Opacity(.7)),
            HStack(8, tools.ToArray()).Grid(column: 1));
        var action = Button(HStack(6, Icon(FontIcon(clean ? "\uE74D" : mode.Glyph, fontSize: 14)),
            TextBlock(L.Text(clean ? "review.delete" : mode.Action + ".primary"))), OnActClick)
            .AutomationName(L.Text(clean ? "review.delete" : mode.Action + ".primary"))
            .AccentButton().IsEnabled(summary.Selected > 0);
        if (clean)
            action = action.Set(button =>
            {
                foreach (var suffix in new[] { "", "PointerOver", "Pressed" })
                    button.Resources["AccentButtonBackground" + suffix] =
                        Microsoft.UI.Xaml.Application.Current.Resources["DangerButtonBackground" + suffix];
            });
        var footer = Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            TextBlock(L.Format(mode.SummaryKey, summary.Selected, summary.Total,
                DisplayFormat.Bytes(summary.SelectedBytes), DisplayFormat.Bytes(summary.TotalBytes)))
                .VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center),
            HStack(8, Button(L.Text("review.back"), () => OnGameSelected(null)), action).Grid(column: 1));

        return Grid([GridSize.Star()], [GridSize.Auto, GridSize.Star(), GridSize.Auto],
            header, FileRules().Grid(row: 1).Margin(0, 12), footer.Grid(row: 2));
    }
}
