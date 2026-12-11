using System.Text.RegularExpressions;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;

namespace UI.Views;

internal static partial class Dialogs
{
    [GeneratedRegex(@"(\*\*[^*]+\*\*|\[[^\]]+\]\([^)]+\))")]
    private static partial Regex InlinePattern();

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
        using var reader = new StringReader(L.Text("disclaimer.body"));
        while (reader.ReadLine() is { } raw)
        {
            var line = raw.Trim();
            if (line.Length == 0) continue;

            if (line.StartsWith("## ", StringComparison.Ordinal))
            {
                body.Children.Add(new TextBlock
                {
                    Text = line[3..],
                    FontSize = 15,
                    FontWeight = FontWeights.SemiBold,
                    Margin = new Thickness(0, 4, 0, 0)
                });
            }
            else if (line is "-" or "---" or "***")
            {
                body.Children.Add(new Border
                {
                    Height = 1,
                    Margin = new Thickness(0, 2, 0, 2),
                    Background = Application.Current.Resources.TryGetValue("DividerStrokeColorDefaultBrush",
                        out var divider)
                        ? (Brush)divider
                        : null
                });
            }
            else
            {
                var paragraph = new TextBlock { TextWrapping = TextWrapping.Wrap };
                if (line.StartsWith("- ", StringComparison.Ordinal))
                {
                    paragraph.Inlines.Add(new Run { Text = "•  " });
                    line = line[2..];
                }

                foreach (var segment in InlinePattern().Split(line))
                {
                    if (segment.Length == 0) continue;

                    if (segment.StartsWith("**", StringComparison.Ordinal) &&
                        segment.EndsWith("**", StringComparison.Ordinal))
                    {
                        paragraph.Inlines.Add(new Bold { Inlines = { new Run { Text = segment[2..^2] } } });
                    }
                    else if (segment.StartsWith('[') && segment.EndsWith(')') &&
                             segment.IndexOf("](", StringComparison.Ordinal) is > 1 and var end)
                    {
                        var link = new Hyperlink { NavigateUri = new Uri(segment[(end + 2)..^1]) };
                        if (Application.Current.Resources.TryGetValue("AccentTextFillColorPrimaryBrush", out var accent))
                            link.Foreground = (Brush)accent;
                        link.Inlines.Add(new Run { Text = segment[1..end] });
                        paragraph.Inlines.Add(link);
                    }
                    else
                    {
                        paragraph.Inlines.Add(new Run { Text = segment });
                    }
                }

                body.Children.Add(paragraph);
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
