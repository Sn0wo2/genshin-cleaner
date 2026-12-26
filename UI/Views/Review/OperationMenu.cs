using UI.Utils;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private Element OperationMenu()
    {
        void Select(string key)
        {
            var target = PreviewMode.Modes[key];
            if (_state.Busy || _state.Selected == null || _state.Mode == target) return;
            _state.Mode = target;
            _ = RefreshPreview();
        }

        async void Inspect(bool sync)
        {
            if (_state.Busy || _state.Selected is not { } root) return;
            var started = false;
            try
            {
                if (sync && await ShowAsync(L.Text("manifest.sync"), TextBlock(L.Text("manifest.confirm")).TextWrapping(),
                    L.Text("manifest.sync"), L.Text("dialog.cancel")) != Microsoft.UI.Xaml.Controls.ContentDialogResult.Primary) return;
                if (_state.Busy || _state.Selected != root) return;
                started = true;
                SetBusy("manifest.progress");
                var result = sync
                    ? await _backend.Act("stub", root, [], null, NewUiProgress())
                    : await _backend.Preview("verify", root, NewUiProgress());
                var outcome = ProtocolData.DeleteFrom(result.Data);
                if (sync && result.Partial && outcome?.Manifests?.PermissionDenied == true &&
                    await ConfirmElevation("manifest", outcome.Failed?.Length ?? 0) &&
                    await _backend.ElevatedAct("stub", root, [], null) is { } retry)
                {
                    result = retry;
                    outcome = ProtocolData.DeleteFrom(result.Data);
                }

                await ShowInfo(L.Text(sync ? "manifest.sync" : "manifest.check"),
                    (outcome?.Manifests?.ToString() ?? result.Msg) + DisplayFormat.Failures(outcome?.Failed ?? []));
            }
            catch (Exception ex)
            {
                await ShowInfo(L.Text("error.title"), ex.Message);
            }
            finally
            {
                if (started) SetBusy(null);
            }
        }

        var menu = HStack(8,
            DropDownButton(L.Text("review.previewAction"), MenuItems(
                MenuItem(L.Text("review.title"), () => Select("Clean")),
                MenuItem(L.Text("stub.previewTitle"), () => Select("Lock")),
                MenuItem(L.Text("review.unstub"), () => Select("Unlock")),
                MenuItem(L.Text("manifest.check"), () => Inspect(false)),
                MenuItem(L.Text("manifest.sync"), () => Inspect(true)))),
            Button(L.Text("review.move"), () => Select("Link")),
            DropDownButton(L.Text("review.optimize"), MenuItems(
                MenuItem(L.Text("review.hardlinks"), () => Select("Dedupe")),
                MenuItem(L.Text("compress.previewTitle"), () => Select("Compress")))));
        if (_state.Mode == PreviewMode.Clean || _state.Mode.Group == "Lock") return menu;

        var options = PreviewMode.Modes.Where(pair => pair.Value.Group == _state.Mode.Group).Select(pair =>
        {
            var label = pair.Key switch
            {
                "Compress" or "Decompress" => pair.Value.Action + ".previewTitle",
                _ => pair.Value.Action + ".primary"
            };
            return RadioButton(L.Text(label), pair.Value == _state.Mode, check =>
            {
                if (check) Select(pair.Key);
            });
        });
        return VStack(8, menu, HStack(16, options.ToArray()));
    }
}
