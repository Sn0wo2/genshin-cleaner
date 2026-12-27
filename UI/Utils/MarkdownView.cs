using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using Microsoft.UI.Reactor.Markdown;
using static Microsoft.UI.Reactor.Advanced.Factories;
using static Microsoft.UI.Reactor.Factories;

namespace UI.Utils;

internal static class MarkdownView
{
    private static readonly MarkdownOptions Style = new()
    {
        ParserFlags = MarkdownParserFlags.DialectGitHub | MarkdownParserFlags.NoHtml,
        Image = (alt, _) => TextBlock(alt)
    };

    internal static Element Render(string text) =>
        ScrollViewer(Markdown(text, Style).Margin(0, 4, 12, 8))
            .HorizontalScrollMode(Microsoft.UI.Xaml.Controls.ScrollMode.Disabled)
            .Set(view => view.HorizontalScrollBarVisibility = Microsoft.UI.Xaml.Controls.ScrollBarVisibility.Disabled);
}