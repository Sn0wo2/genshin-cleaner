using UI.Utils;
using Microsoft.UI.Reactor.Core;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Localization;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace UI;

internal static class App
{
    [STAThread]
    private static void Main()
    {
        AppDomain.CurrentDomain.UnhandledException += (_, e) =>
            Diagnostics.Log("unhandled", (e.ExceptionObject as Exception)?.HResult);
        _ = Task.Run(() => Diagnostics.Log("startup"));
        ReactorStrings.Resolver = static (key, _) => key switch
        {
            ReactorStringKeys.MarkdownAlertNote => L.Text("alert.note"),
            ReactorStringKeys.MarkdownAlertTip => L.Text("alert.tip"),
            ReactorStringKeys.MarkdownAlertImportant => L.Text("alert.important"),
            ReactorStringKeys.MarkdownAlertWarning => L.Text("alert.warning"),
            ReactorStringKeys.MarkdownAlertCaution => L.Text("alert.caution"),
            _ => null
        };
        ReactorApp.Run<MainPage>(new WindowSpec
        {
            Title = L.Text("app.title"),
            Width = 1280,
            Height = 920,
            Icon = WindowIcon.FromPath(Path.Combine(AppContext.BaseDirectory, "Assets", "AppIcon.ico")),
            Backdrop = BackdropChoice.Of(BackdropKind.Mica),
            ExtendsContentIntoTitleBar = true
        }, _ =>
        {
            Application.Current.UnhandledException += (_, e) => Diagnostics.Log("unhandled", e.Exception?.HResult);
            var resources = new ResourceDictionary();
            resources["DangerButtonBackground"] = new SolidColorBrush(Color.FromArgb(255, 196, 43, 28));
            resources["DangerButtonBackgroundPointerOver"] = new SolidColorBrush(Color.FromArgb(255, 209, 52, 56));
            resources["DangerButtonBackgroundPressed"] = new SolidColorBrush(Color.FromArgb(255, 167, 33, 15));
            Application.Current.Resources.MergedDictionaries.Add(resources);
        });
    }
}