using Markdig;
using Markdig.Extensions.Alerts;
using Markdig.Syntax;
using Markdig.Syntax.Inlines;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;

namespace UI.Views;

internal static class Dialogs
{
    internal static Task ShowInfo(XamlRoot root, string title, string message)
    {
        return new ContentDialog
            {
                Title = title,
                Content = new ScrollViewer
                {
                    MaxHeight = 420,
                    VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                    Content = new TextBlock { Text = message, TextWrapping = TextWrapping.Wrap }
                },
                CloseButtonText = L.Text("dialog.ok"),
                XamlRoot = root
            }
            .ShowAsync().AsTask();
    }

    internal static async Task<bool> ConfirmAction(XamlRoot root, string action, string install, int count,
        string bytes, string? linkDir)
    {
        var dialog = new ContentDialog
        {
            Title = L.Text(action + ".confirmTitle"),
            Content = new StackPanel
            {
                Spacing = 8,
                Children =
                {
                    new TextBlock
                    {
                        Text = install,
                        FontWeight = FontWeights.Medium,
                        TextTrimming = TextTrimming.CharacterEllipsis
                    },
                    new TextBlock
                    {
                        Text = L.Format(action + ".confirmBody", count, bytes, linkDir ?? ""),
                        TextWrapping = TextWrapping.Wrap,
                        Opacity = 0.8
                    }
                }
            },
            PrimaryButtonText = L.Text(action + ".primary"),
            CloseButtonText = L.Text("dialog.cancel"),
            DefaultButton = ContentDialogButton.Primary,
            XamlRoot = root
        };

        if (action == "delete")
        {
            var resources = Application.Current.Resources;
            dialog.Resources["AccentButtonBackground"] = resources["DangerButtonBackground"];
            dialog.Resources["AccentButtonBackgroundPointerOver"] = resources["DangerButtonBackgroundPointerOver"];
            dialog.Resources["AccentButtonBackgroundPressed"] = resources["DangerButtonBackgroundPressed"];
        }

        return await dialog.ShowAsync() == ContentDialogResult.Primary;
    }

    internal static async Task<bool> ConfirmElevation(XamlRoot root, string action, int failureCount)
    {
        return await new ContentDialog
        {
            Title = L.Text(action + ".elevateTitle"),
            Content = L.Format(action + ".elevateBody", failureCount),
            PrimaryButtonText = L.Text(action + ".elevatePrimary"),
            CloseButtonText = L.Text("dialog.cancel"),
            DefaultButton = ContentDialogButton.Primary,
            XamlRoot = root
        }.ShowAsync() == ContentDialogResult.Primary;
    }

    internal static async Task ShowDisclaimer(XamlRoot root, bool countdown)
    {
        var body = new StackPanel { Spacing = 8 };
        var pipeline = new MarkdownPipelineBuilder().UseAlertBlocks().DisableHtml().Build();
        var document = Markdown.Parse(L.Text("disclaimer.body"), pipeline);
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

        var hint = new TextBlock
        {
            Style = (Style)Application.Current.Resources["CaptionTextBlockStyle"],
            Foreground = (Brush)Application.Current.Resources["TextFillColorSecondaryBrush"],
            TextWrapping = TextWrapping.Wrap
        };

        var dialog = new ContentDialog
        {
            Title = L.Text(countdown ? "disclaimer.title" : "about.title"),
            Content = new ScrollViewer
            {
                MaxHeight = 480,
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                Content = new StackPanel { Spacing = 12, Children = { body, hint } }
            },
            PrimaryButtonText = L.Text("disclaimer.accept"),
            IsPrimaryButtonEnabled = !countdown,
            DefaultButton = ContentDialogButton.Primary,
            XamlRoot = root
        };

        DispatcherTimer? timer = null;
        if (countdown)
        {
            var remaining = 5;
            hint.Text = L.Format("disclaimer.countdown", remaining);
            timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
            timer.Tick += (_, _) =>
            {
                if (--remaining > 0)
                {
                    hint.Text = L.Format("disclaimer.countdown", remaining);
                    return;
                }

                timer.Stop();
                dialog.IsPrimaryButtonEnabled = true;
                hint.Text = "";
            };
            timer.Start();
        }

        try
        {
            await dialog.ShowAsync();
            L.AcceptDisclaimer();
        }
        finally
        {
            timer?.Stop();
        }
    }
}
