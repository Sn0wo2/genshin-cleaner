using UI.Utils;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;

namespace UI;

public sealed partial class MainPage
{
    private Element OperationMenu()
    {
        void Select(PreviewMode target)
        {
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
                    ? await _backend.Act("stub", root, [], progress: _reporter)
                    : await _backend.Run("verify", root, _reporter, _lifetime.Token);
                var outcome = ProtocolData.DeleteFrom(result.Data);
                if (sync && result.Partial && outcome?.Manifests?.PermissionDenied == true &&
                    await ConfirmElevation("manifest", outcome.Failed?.Length ?? 0) &&
                    await _backend.ElevatedAct("stub", root, []) is { } retry)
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
                MenuItem(L.Text("review.title"), () => Select(PreviewMode.Clean)),
                MenuItem(L.Text("stub.previewTitle"), () => Select(PreviewMode.Lock)),
                MenuItem(L.Text("review.unstub"), () => Select(PreviewMode.Unlock)),
                MenuItem(L.Text("manifest.check"), () => Inspect(false)),
                MenuItem(L.Text("manifest.sync"), () => Inspect(true)))),
            Button(L.Text("review.move"), () => Select(PreviewMode.Link[0])),
            DropDownButton(L.Text("review.optimize"), MenuItems(
                MenuItem(L.Text("review.hardlinks"), () => Select(PreviewMode.Dedupe[0])),
                MenuItem(L.Text("compress.previewTitle"), () => Select(PreviewMode.Compress[0])))));
        var modes = PreviewMode.Link.Contains(_state.Mode) ? PreviewMode.Link
            : PreviewMode.Compress.Contains(_state.Mode) ? PreviewMode.Compress
            : PreviewMode.Dedupe.Contains(_state.Mode) ? PreviewMode.Dedupe : null;
        if (modes == null) return menu;

        var suffix = modes == PreviewMode.Compress ? ".previewTitle" : ".primary";
        var options = modes.Select(mode =>
            RadioButton(L.Text(mode.Action + suffix), mode == _state.Mode, check =>
            {
                if (check) Select(mode);
            }));
        return VStack(8, menu, HStack(16, options.ToArray()));
    }
}
