using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;

namespace UI.Views;

internal static class Dialogs
{
    internal static async Task ShowUpdate(XamlRoot root, string version, string notes, Uri url)
    {
        var dialog = new ContentDialog
        {
            XamlRoot = root,
            Title = $"{L.Text("update.available")} {version}",
            Content = new ScrollViewer
            {
                MaxHeight = 420,
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                Content = Utils.MarkdownView.Parse(notes ?? "")
            },
            PrimaryButtonText = L.Text("update.open"),
            CloseButtonText = L.Text("dialog.cancel")
        };
        if (await dialog.ShowAsync() == ContentDialogResult.Primary)
            await Windows.System.Launcher.LaunchUriAsync(url);
    }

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
        var body = Utils.MarkdownView.Parse(L.Text("disclaimer.body"));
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
