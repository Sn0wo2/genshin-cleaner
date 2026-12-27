using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;
using UI.Utils;

namespace UI;

public sealed partial class MainPage
{
    private string? _busyKey;
    private Progress? _progress;
    private Progress<Progress>? _reporter;

    private void SetBusy(string? msgKey)
    {
        _state.Busy = msgKey != null;
        _busyKey = msgKey;
        _progress = null;
        _reporter = null;
        if (_state.Busy)
        {
            long lastRender = 0;
            _reporter = new Progress<Progress>();
            _reporter.ProgressChanged += (sender, progress) =>
            {
                if (sender != _reporter) return;
                var now = Environment.TickCount64;
                if (now - lastRender < 50 && progress.FilesDone < progress.FilesTotal) return;
                lastRender = now;
                _progress = progress;
                Refresh();
            };
        }
        Refresh();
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
