using System.Globalization;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace UI;

internal static class Utils
{
    private static readonly string[] ByteUnits = ["B", "KB", "MB", "GB", "TB"];

    internal static CultureInfo GetCulture(string locale)
    {
        try
        {
            return CultureInfo.GetCultureInfo(locale);
        }
        catch (CultureNotFoundException)
        {
            return CultureInfo.InvariantCulture;
        }
    }

    internal static string FormatBytes(long bytes)
    {
        var unit = 0;
        var value = (double)bytes;
        while (value >= 1024 && unit < ByteUnits.Length - 1)
        {
            value /= 1024;
            unit++;
        }

        return $"{value:0.#} {ByteUnits[unit]}";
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
}
