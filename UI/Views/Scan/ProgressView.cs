using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;
using UI.Utils;

namespace UI;

public sealed partial class MainPage
{
    private string? _busyKey;
    private Progress? _progress;
    private int _operation;

    private IProgress<Progress> NewUiProgress()
    {
        var operation = ++_operation;
        long lastRender = 0;
        return new Progress<Progress>(p =>
        {
            if (!_state.Busy || operation != _operation) return;
            var now = Environment.TickCount64;
            if (now - lastRender < 50 && p.FilesDone < p.FilesTotal) return;
            lastRender = now;
            _progress = p;
            Refresh();
        });
    }

    private Element ProgressView()
    {
        var p = _progress;
        var fraction = p?.BytesTotal > 0 ? (double)p.BytesDone / p.BytesTotal
            : p?.FilesTotal > 0 ? (double)p.FilesDone / p.FilesTotal : (double?)null;
        var message = L.Text(_busyKey!);
        if (fraction != null && p != null)
            message += $"\n{p.FilesDone}/{p.FilesTotal} · {DisplayFormat.Bytes(p.BytesDone)}/{DisplayFormat.Bytes(p.BytesTotal)}";
        return VStack(8, fraction == null ? ProgressIndeterminate() : Progress(Math.Clamp(fraction.Value, 0, 1) * 100),
            TextBlock(message).Center(),
            _autoScan != null ? Button(L.Text("install.browse"), () => _autoScan?.Cancel()).Center() : Empty()).Width(420).Center();
    }
}
