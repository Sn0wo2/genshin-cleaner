using Markdig;
using Markdig.Extensions.Alerts;
using Markdig.Syntax;
using Markdig.Syntax.Inlines;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;

namespace UI.Utils;

internal static class MarkdownView
{
    private static readonly MarkdownPipeline Pipeline = new MarkdownPipelineBuilder().UseAlertBlocks().DisableHtml().Build();

    internal static StackPanel Parse(string markdown)
    {
        var body = new StackPanel { Spacing = 8 };
        var document = Markdown.Parse(markdown, Pipeline);
        foreach (var block in document.Descendants<Markdig.Syntax.Block>())
        {
            if (block is ThematicBreakBlock)
                body.Children.Add(new Border
                {
                    Height = 1, Background = (Brush)Application.Current.Resources["DividerStrokeColorDefaultBrush"]
                });

            if (block is not LeafBlock { Inline: { } inline }) continue;
            var text = new TextBlock { TextWrapping = TextWrapping.Wrap };
            if (block is HeadingBlock)
            {
                text.FontSize = 15;
                text.FontWeight = FontWeights.SemiBold;
            }
            if (block.Parent is ListItemBlock item && item[0] == block)
                text.Inlines.Add(new Run { Text = item.Parent is ListBlock { IsOrdered: true } ? $"{item.Order}.  " : "•  " });
            if (block.Parent is AlertBlock alert)
            {
                text.Margin = new Thickness(12, 0, 0, 0);
                if (alert[0] == block)
                    text.Inlines.Add(new Run { Text = $"{alert.Kind}  ", FontWeight = FontWeights.Bold });
            }
            Render(inline, text.Inlines);
            body.Children.Add(text);
        }

        static void Render(ContainerInline source, InlineCollection target)
        {
            foreach (var node in source)
            {
                Microsoft.UI.Xaml.Documents.Inline element = node switch
                {
                    EmphasisInline { DelimiterCount: 2 } => new Bold(),
                    EmphasisInline => new Italic(),
                    LinkInline link when Uri.TryCreate(link.Url, UriKind.Absolute, out var uri)
                        && uri.Scheme is "http" or "https" => new Hyperlink { NavigateUri = uri },
                    ContainerInline => new Span(),
                    LineBreakInline => new LineBreak(),
                    CodeInline code => new Run { Text = code.Content, FontFamily = new FontFamily("Consolas") },
                    HtmlEntityInline entity => new Run { Text = entity.Transcoded.ToString() },
                    _ => new Run { Text = node.ToString() }
                };
                if (element is Span span) Render((ContainerInline)node, span.Inlines);
                target.Add(element);
            }
        }

        return body;
    }
}
