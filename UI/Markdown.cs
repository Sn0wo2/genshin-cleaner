using System.Text.RegularExpressions;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;
using Windows.System;

namespace UI;

internal static partial class Markdown
{
    [GeneratedRegex(@"(\*\*[^*]+\*\*|\[[^\]]+\]\([^)]+\))")]
    private static partial Regex InlinePattern();

    internal static StackPanel Build(string text)
    {
        var panel = new StackPanel { Spacing = 8 };

        foreach (var raw in text.Replace("\r\n", "\n").Split('\n'))
        {
            var line = raw.Trim();
            if (line.Length == 0) continue;

            if (line.StartsWith("## "))
            {
                panel.Children.Add(new TextBlock
                {
                    Text = line[3..],
                    FontSize = 15,
                    FontWeight = FontWeights.SemiBold,
                    Margin = new Thickness(0, 4, 0, 0)
                });
            }
            else if (line is "-" or "---" or "***")
            {
                panel.Children.Add(new Border
                {
                    Height = 1,
                    Margin = new Thickness(0, 2, 0, 2),
                    Background = Application.Current.Resources.TryGetValue("DividerStrokeColorDefaultBrush",
                        out var divider)
                        ? (Brush)divider
                        : null
                });
            }
            else if (line.StartsWith("- "))
            {
                var bullet = new TextBlock { TextWrapping = TextWrapping.Wrap };
                bullet.Inlines.Add(new Run { Text = "•  " });
                AddInlines(bullet.Inlines, line[2..]);
                panel.Children.Add(bullet);
            }
            else
            {
                var paragraph = new TextBlock { TextWrapping = TextWrapping.Wrap };
                AddInlines(paragraph.Inlines, line);
                panel.Children.Add(paragraph);
            }
        }

        return panel;
    }

    private static void AddInlines(InlineCollection inlines, string text)
    {
        foreach (var segment in InlinePattern().Split(text))
        {
            if (segment.Length == 0) continue;

            if (segment.StartsWith("**") && segment.EndsWith("**"))
            {
                inlines.Add(new Bold { Inlines = { new Run { Text = segment[2..^2] } } });
            }
            else if (segment.StartsWith('[') && segment.EndsWith(')'))
            {
                var end = segment.IndexOf("](", StringComparison.Ordinal);
                if (end > 1)
                {
                    var url = segment[(end + 2)..^1];
                    var link = new Hyperlink();
                    if (Application.Current.Resources.TryGetValue("AccentTextFillColorPrimaryBrush",
                            out var accent))
                        link.Foreground = (Brush)accent;
                    link.Inlines.Add(new Run { Text = segment[1..end] });
                    link.Click += async (_, _) => await Launcher.LaunchUriAsync(new Uri(url));
                    inlines.Add(link);

                    continue;
                }

                inlines.Add(new Run { Text = segment });
            }
            else
            {
                inlines.Add(new Run { Text = segment });
            }
        }
    }
}
