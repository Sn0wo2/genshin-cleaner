using UI.Utils;
using static Microsoft.UI.Reactor.Factories;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace UI;

public sealed partial class MainPage
{
    private ContentDialogElement? _dialog;
    private Action<ContentDialogElement?> _setDialog = null!;

    private TaskCompletionSource<ContentDialogResult>? _pendingDialog;

    private async Task<ContentDialogResult> ShowAsync(string title, Element content, string primaryText, string closeText,
        ContentDialogButton defaultButton = ContentDialogButton.None, int countdown = 0,
        Action<ContentDialog>? configure = null)
    {
        while (!_lifetime.IsCancellationRequested && _pendingDialog is { } pending)
            await pending.Task;
        if (_lifetime.IsCancellationRequested) return ContentDialogResult.None;

        var completion = new TaskCompletionSource<ContentDialogResult>(TaskCreationOptions.RunContinuationsAsynchronously);
        var dialog = ContentDialog(title, content, primaryText).Closed(result =>
        {
            if (_pendingDialog != completion) return;
            _pendingDialog = null;
            _setDialog(null);
            completion.TrySetResult(result);
        });
        if (configure != null) dialog = dialog.Set(configure);
        _pendingDialog = completion;
        for (;; countdown--)
        {
            _setDialog(dialog with
            {
                IsOpen = true, CloseButtonText = closeText, DefaultButton = defaultButton,
                IsPrimaryButtonEnabled = countdown == 0,
                PrimaryButtonText = countdown == 0 ? primaryText : L.Format("disclaimer.countdown", countdown)
            });
            if (countdown == 0) break;
            await Task.WhenAny(completion.Task, Task.Delay(1000));
            if (completion.Task.IsCompleted) break;
        }
        return await completion.Task;
    }

    private async Task ShowUpdate(string version, string? notes, Uri url)
    {
        var content = MarkdownView.Render(string.IsNullOrWhiteSpace(notes) ? L.Text("update.noNotes") : notes).MaxHeight(420);
        if (await ShowAsync($"{L.Text("update.available")} {version}", content,
                L.Text("update.open"), L.Text("dialog.cancel")) == ContentDialogResult.Primary)
            await Windows.System.Launcher.LaunchUriAsync(url);
    }

    private Task ShowInfo(string title, string message)
        => ShowAsync(title, ScrollViewer(TextBlock(message).TextWrapping())
            .HorizontalScrollMode(ScrollMode.Disabled)
            .Set(view => view.HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled).MaxHeight(420), "", L.Text("dialog.ok"));

    private async Task<bool> ConfirmAction(string action, string install, int count,
        string bytes, string? linkDir)
    {
        var content = VStack(8,
            TextBlock(install).Set(block =>
            {
                block.FontWeight = FontWeights.Medium;
                block.TextTrimming = TextTrimming.CharacterEllipsis;
            }),
            TextBlock(L.Format(action + ".confirmBody", count, bytes, linkDir ?? ""))
                .TextWrapping(TextWrapping.Wrap)
                .Opacity(.8));

        var result = await ShowAsync(L.Text(action + ".confirmTitle"), content,
            L.Text(action + ".primary"), L.Text("dialog.cancel"), ContentDialogButton.Primary,
            configure: dialog =>
            {
                if (action != "delete") return;
                var resources = Application.Current.Resources;
                dialog.Resources["AccentButtonBackground"] = resources["DangerButtonBackground"];
                dialog.Resources["AccentButtonBackgroundPointerOver"] = resources["DangerButtonBackgroundPointerOver"];
                dialog.Resources["AccentButtonBackgroundPressed"] = resources["DangerButtonBackgroundPressed"];
            });
        return result == ContentDialogResult.Primary;
    }

    private async Task<bool> ConfirmElevation(string action, int failureCount)
        => await ShowAsync(L.Text(action + ".elevateTitle"),
            TextBlock(L.Format(action + ".elevateBody", failureCount)).TextWrapping(),
            L.Text(action + ".elevatePrimary"), L.Text("dialog.cancel"), ContentDialogButton.Primary)
            == ContentDialogResult.Primary;

    private async Task ShowDisclaimer(bool countdown)
    {
        var result = await ShowAsync(L.Text(countdown ? "disclaimer.title" : "about.title"),
            MarkdownView.Render(L.Text("disclaimer.body")).MaxHeight(480),
            L.Text("disclaimer.accept"), "", ContentDialogButton.Primary, countdown ? 5 : 0);
        if (result == ContentDialogResult.Primary && countdown) L.AcceptDisclaimer();
    }
}
