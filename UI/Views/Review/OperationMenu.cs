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

        var menu = HStack(8,
            DropDownButton(L.Text("review.previewAction"), MenuItems(
                MenuItem(L.Text("review.title"), () => Select("Clean")),
                MenuItem(L.Text("stub.previewTitle"), () => Select("Lock")))),
            Button(L.Text("review.move"), () => Select("Link")),
            DropDownButton(L.Text("review.optimize"), MenuItems(
                MenuItem(L.Text("review.hardlinks"), () => Select("Dedupe")),
                MenuItem(L.Text("compress.previewTitle"), () => Select("Compress")))));
        if (_state.Mode == PreviewMode.Clean) return menu;

        var options = PreviewMode.Modes.Where(pair => pair.Value.Group == _state.Mode.Group).Select(pair =>
        {
            var label = pair.Key switch
            {
                "Unlock" => "review.unstub",
                "Lock" or "Compress" or "Decompress" => pair.Value.Action + ".previewTitle",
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
