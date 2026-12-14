using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private Element FileRules()
    {
        var groups = _state.Rules.Select(group =>
        {
            var note = group.Note;
            var title = TextBlock(group.Title).SemiBold().TextWrapping();
            var header = Grid([GridSize.Auto, GridSize.Star(), GridSize.Auto], [GridSize.Auto],
                CheckBox(group.Selected, selected =>
                {
                    group.Selected = selected;
                    Refresh();
                }).MinWidth(32),
                VStack(2, title, note.Length == 0 ? Empty() : TextBlock(note).TextWrapping().FontSize(12).Opacity(.65))
                    .Grid(column: 1).Margin(8, 0),
                TextBlock(group.Summary).FontSize(12).Opacity(.65).Grid(column: 2)
                    .VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center));

            var files = group.Files;
            var content = group.Expanded ? VirtualList(files.Count, index =>
            {
                var file = files[index];
                return Grid([GridSize.Star(), GridSize.Auto], [GridSize.Auto],
                    CheckBox(file.Selected, selected =>
                    {
                        file.Selected = selected;
                        Refresh();
                    }, TextBlock(file.Path).TextTrimming(Microsoft.UI.Xaml.TextTrimming.CharacterEllipsis)),
                    TextBlock(file.SizeText).FontSize(12).Opacity(.65).Grid(column: 1)
                        .VerticalAlignment(Microsoft.UI.Xaml.VerticalAlignment.Center))
                    .ToolTip(file.TooltipText).Height(40);
            }, itemHeight: 40).Height(Math.Min(420, files.Count * 40)) : Empty();

            return Expander("", content, group.Expanded, expanded =>
            {
                group.Expanded = expanded;
                Refresh();
            }).HeaderContent(header).HorizontalAlignment(Microsoft.UI.Xaml.HorizontalAlignment.Stretch)
                .HorizontalContentAlignment(Microsoft.UI.Xaml.HorizontalAlignment.Stretch);
        });
        return ScrollViewer(VStack(8, groups.ToArray()))
            .HorizontalScrollMode(Microsoft.UI.Xaml.Controls.ScrollMode.Disabled)
            .Set(view => view.HorizontalScrollBarVisibility = Microsoft.UI.Xaml.Controls.ScrollBarVisibility.Disabled);
    }
}
