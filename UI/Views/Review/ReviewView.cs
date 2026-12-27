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

        var groups = new List<Element>(_state.Rules.Count);
        int total = 0, selectedCount = 0, standard = 0, selectedStandard = 0;
        long totalBytes = 0, selectedBytes = 0;
        foreach (var group in _state.Rules)
        {
            var files = group.Files;
            var count = 0;
            long size = 0;
            checked
            {
                foreach (var file in files)
                {
                    size += file.Size;
                    if (!file.Selected) continue;
                    count++;
                    selectedBytes += file.Size;
                }
                totalBytes += size;
                total += files.Count;
                selectedCount += count;
                if (group.CanSelectAll)
                {
                    standard += files.Count;
                    selectedStandard += count;
                }
            }
            groups.Add(FileRules(group, count, size));
        }
        var view = ScrollViewer(VStack(8, groups.ToArray()))
            .HorizontalScrollMode(Microsoft.UI.Xaml.Controls.ScrollMode.Disabled)
            .Set(view => view.HorizontalScrollBarVisibility = Microsoft.UI.Xaml.Controls.ScrollBarVisibility.Disabled);

        var tools = new List<Element>();
        if (standard > 0)
        {
            bool? all = selectedStandard == 0 ? false : selectedStandard == standard ? true : null;
            tools.Add(CheckBox(all, selected =>
            {
                foreach (var group in _state.Rules)
                    if (group.CanSelectAll) group.Selected = selected;
                Refresh();
            }, L.Text(standard != total ? "review.selectSafe" : "review.selectAll")));
        }
        tools.Add(refresh);
        var header = Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            VStack(4, TextBlock(title).FontSize(20).SemiBold(),
                TextBlock(L.Text(clean ? "review.subtitle" : mode.Action + ".previewSubtitle")).TextWrapping().Opacity(.7)),
            HStack(8, tools.ToArray()).Grid(column: 1));
        var label = L.Text(clean ? "review.delete" : mode.Action + ".primary");
        var action = Button(HStack(6, Icon(FontIcon(mode.Glyph, fontSize: 14)),
            TextBlock(label)), OnActClick)
            .AutomationName(label)
            .AccentButton().IsEnabled(selectedCount > 0);
        if (clean)
            action = action.Set(button =>
            {
                foreach (var suffix in new[] { "", "PointerOver", "Pressed" })
                    button.Resources["AccentButtonBackground" + suffix] =
                        Microsoft.UI.Xaml.Application.Current.Resources["DangerButtonBackground" + suffix];
            });
        var footer = Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
            TextBlock(L.Format(mode.SummaryKey, selectedCount, total,
                DisplayFormat.Bytes(selectedBytes), DisplayFormat.Bytes(totalBytes)))
                .VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center),
            HStack(8, Button(L.Text("review.back"), () => OnGameSelected(null)), action).Grid(column: 1));

        return Grid([GridSize.Star()], [GridSize.Auto, GridSize.Star(), GridSize.Auto],
            header, view.Grid(row: 1).Margin(0, 12), footer.Grid(row: 2));
    }
}
