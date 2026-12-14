using Markdig;
using Markdig.Extensions.Alerts;
using Markdig.Renderers.Normalize;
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

    private static readonly MarkdownPipeline Pipeline = new MarkdownPipelineBuilder()
        .UseAlertBlocks().UsePipeTables().UseEmphasisExtras().DisableHtml().Build();

    internal static Element Render(string text)
    {
        // https://github.com/microsoft/microsoft-ui-reactor/issues/1864
        var parts = new List<Element>();
        var offset = 0;
        foreach (var alert in Markdig.Markdown.Parse(text, Pipeline).OfType<AlertBlock>())
        {
            var bar = alert.Kind.ToString().ToUpperInvariant() switch
            {
                "NOTE" => InfoBar(L.Text("alert.note")).Informational(),
                "TIP" => InfoBar(L.Text("alert.tip")).Success(),
                "IMPORTANT" => InfoBar(L.Text("alert.important")).Informational(),
                "WARNING" => InfoBar(L.Text("alert.warning")).Warning(),
                "CAUTION" => InfoBar(L.Text("alert.caution")).Error(),
                _ => null
            };
            if (bar is null) continue;

            var before = text[offset..alert.Span.Start].TrimEnd();
            if (before.Length > 0) parts.Add(Markdown(before, Style));
            offset = alert.Span.End + 1;

            using var writer = new StringWriter();
            var renderer = new NormalizeRenderer(writer);
            Pipeline.Setup(renderer);
            renderer.WriteChildren(alert);
            var body = Markdown(writer.ToString().TrimEnd(), Style).Margin(0, 0, 16, 12);
            parts.Add(bar.IsClosable(false).Content(body) with { IsOpen = true });
        }

        var tail = text[offset..].TrimStart('\r', '\n');
        if (tail.Length > 0) parts.Add(Markdown(tail, Style));
        return ScrollViewer(VStack(12, parts.ToArray()).Margin(0, 4, 12, 8))
            .HorizontalScrollMode(Microsoft.UI.Xaml.Controls.ScrollMode.Disabled)
            .Set(view => view.HorizontalScrollBarVisibility = Microsoft.UI.Xaml.Controls.ScrollBarVisibility.Disabled);
    }
}