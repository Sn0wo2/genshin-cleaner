using Microsoft.Windows.Storage.Pickers;
using Microsoft.UI.Xaml;
using Microsoft.UI.Reactor;
using Microsoft.UI.Reactor.Core;
using static Microsoft.UI.Reactor.Factories;
using UI.Utils;

namespace UI;

public sealed partial class MainPage : Component
{
    private static readonly string BackendPath = Path.Combine(AppContext.BaseDirectory, "genshin-cleaner-backend.exe");
    private readonly Backend _backend = new(BackendPath);
    private readonly CleanerState _state = new();
    private string? _previewError;

    private Action<int>? _invalidate;
    private int _revision;
    private bool _noResults;
    private CancellationTokenSource? _autoScan;

    private CancellationTokenSource _lifetime = null!;
    private Window _window = null!;

    public override Element Render()
    {
        _window = UseWindow()!.NativeWindow;
        (_, _invalidate) = UseState(0);
        (_dialog, _setDialog) = UseState<ContentDialogElement?>(null);
        UseEffect(() =>
        {
            _lifetime = new CancellationTokenSource();
            L.LanguageChanged += OnLanguageChanged;
            var root = _window.Content as FrameworkElement;
            if (root is { IsLoaded: false }) root.Loaded += OnPageLoaded;
            else OnPageLoaded(null, null);
            return () =>
            {
                L.LanguageChanged -= OnLanguageChanged;
                if (root != null) root.Loaded -= OnPageLoaded;
                _invalidate = null;
                _lifetime.Cancel();
                _lifetime.Dispose();
                _pendingDialog?.TrySetResult(Microsoft.UI.Xaml.Controls.ContentDialogResult.None);
                _pendingDialog = null;
            };
        }, []);

        var header = UseMemo(AppHeader, L.CurrentLocale, _state.Busy, _update);
        var top = UseMemo(() =>
        {
            var items = new List<Element> { header };
            if (_state.Installs.Count > 0) items.Add(InstallPicker().IsEnabled(!_state.Busy));
            if (_state.Selected != null) items.Add(OperationMenu().IsEnabled(!_state.Busy));
            return VStack(16, items.ToArray()).Margin(32, 16, 32, 16).Grid(row: 1);
        }, header, _state.Installs, _state.Selected ?? "", _state.Mode);
        var body = UseMemo(() =>
            (_state.Busy ? ProgressView() : _state.Installs.Count == 0 ? StartView() : ReviewView())
            .Margin(32, 0, 32, 24).Grid(row: 2), _revision);
        return Grid([GridSize.Star()], [GridSize.Auto, GridSize.Auto, GridSize.Star()],
            TitleBar(L.Text("app.title")).Icon("ms-appx:///Assets/AppIcon.ico"),
            top, body, _dialog ?? Empty());
    }

    private void OnLanguageChanged(object? sender, EventArgs e)
    {
        _ = Task.Run(() => Diagnostics.Log("language"));
        _window.Title = L.Text("app.title");
        Refresh();
    }

    private void Refresh() => _invalidate?.Invoke(++_revision);

    private async void OnPageLoaded(object? sender, RoutedEventArgs? args)
    {
        if (sender is FrameworkElement root) root.Loaded -= OnPageLoaded;
        await Task.Yield();
        if (_lifetime.IsCancellationRequested || _window.Content is not FrameworkElement { IsLoaded: true }) return;
        if (!L.DisclaimerAccepted)
            await ShowDisclaimer(countdown: true);
        if (!_lifetime.IsCancellationRequested) await CheckUpdate();
    }

    private async void OnActClick()
    {
        var actionStarted = false;
        var needsRefresh = false;
        try
        {
            if (_state is not { Busy: false, Selected: { } root }) return;

            var action = _state.Mode.Action;
            var rules = _state.Rules;
            var files = new List<string>();
            long size = 0;
            foreach (var file in _state.SelectedFiles)
            {
                files.Add(file.Path);
                size = checked(size + file.Size);
            }
            if (files.Count == 0) return;

            string? linkDir = null;
            if (action is "link" or "link-folder")
            {
                var folder = await PickFolderAsync();
                if (folder is null) return;
                linkDir = folder.Path;
            }

            var count = files.Count;
            var bytes = DisplayFormat.Bytes(size);

            if (!await ConfirmAction(action, root, count, bytes, linkDir)) return;
            if (_lifetime.IsCancellationRequested || _state.Busy || !ReferenceEquals(rules, _state.Rules)) return;

            actionStarted = needsRefresh = true;
            _ = Task.Run(() => Diagnostics.Log("apply"));
            SetBusy(action + ".progress");
            var result = await _backend.Act(action, root, files, linkDir, _reporter);
            needsRefresh = result.Status is not 201;

            var outcome = result.Succeeded ? ProtocolData.DeleteFrom(result.Data) : null;
            if (result.Partial && await ConfirmElevation(action, outcome?.Failed?.Length ?? 0) &&
                await _backend.ElevatedAct(action, root, files, linkDir) is { } elevated)
            {
                result = elevated;
                outcome = result.Succeeded ? ProtocolData.DeleteFrom(result.Data) : null;
            }

            if (result.Succeeded)
            {
                var failed = outcome?.Failed ?? [];
                var summary = outcome?.Manifests is { } report ? "\n\n" + report : "";
                if (result.Partial)
                    await ShowInfo(L.Text(action + ".partialTitle"),
                        result.Msg + summary + DisplayFormat.Failures(failed));
                else
                    await ShowInfo(L.Text(action + ".doneTitle"),
                        L.Format(action + ".doneBody", outcome?.DoneItems ?? 0, count,
                            DisplayFormat.Bytes(outcome?.FreedBytes ?? 0), bytes) + summary);

                if (outcome != null && (!result.Partial || failed.Length > 0 && failed.All(f => f.Path != null)))
                {
                    _state.RemoveCompleted(files, failed);
                    needsRefresh = false;
                }
            }
            else
            {
                await ShowInfo(L.Text(action + ".failedTitle"), result.Msg);
            }
        }
        catch (Exception ex)
        {
            _ = Task.Run(() => Diagnostics.Log("apply", ex.HResult));
            await ShowInfo(L.Text("error.title"), ex.ToString());
        }
        finally
        {
            if (needsRefresh)
            {
                _state.Rules = [];
                _previewError = "review.refreshRequired";
            }

            if (actionStarted) SetBusy(null);
        }
    }

    private async void OnScanRequested(bool browse)
    {
        if (_state.Busy) return;
        try
        {
            if (!browse && !File.Exists(BackendPath))
            {
                _ = Task.Run(() => Diagnostics.Log("backend-missing"));
                await ShowInfo(L.Text("scan.backendMissingTitle"), L.Text("scan.backendMissingBody"));
                return;
            }

            _ = Task.Run(() => Diagnostics.Log("scan"));
            using var autoScan = browse ? null : CancellationTokenSource.CreateLinkedTokenSource(_lifetime.Token);
            _autoScan = autoScan;

            for (;; browse = true)
            {
                SetBusy("scan.progress");
                if (!browse)
                {
                    OnGameSelected(null);
                    _noResults = false;
                }
                var folder = browse ? await PickFolderAsync() : null;
                if (_lifetime.IsCancellationRequested || browse && folder is null) return;

                var result = await _backend.List(folder?.Path, _reporter, _autoScan?.Token ?? _lifetime.Token);
                _autoScan = null;
                if (_lifetime.IsCancellationRequested) return;
                if (!browse && autoScan?.IsCancellationRequested == true) continue;
                if (!result.Succeeded)
                {
                    await ShowInfo(L.Text("scan.failedTitle"), result.Msg);
                    return;
                }

                var found = ProtocolData.InstallsFrom(result.Data);
                if (found.Count > 0)
                {
                    if (browse)
                    {
                        var roots = StringComparer.OrdinalIgnoreCase;
                        _state.Installs = _state.Installs.UnionBy(found, i => i.Root, roots).ToList();
                        OnGameSelected(_state.Installs.First(i => roots.Equals(i.Root, found[0].Root)).Root);
                    }
                    else
                    {
                        _state.Installs = found;
                        OnGameSelected(found.Count == 1 ? found[0].Root : null);
                    }
                    break;
                }

                if (browse)
                {
                    await ShowInfo(L.Text("scan.failedTitle"),
                        L.Text("scan.noneBody") + DisplayFormat.Failures(ProtocolData.FailedFrom(result.Data)));
                    return;
                }

                _noResults = true;
            }
        }
        catch (Exception ex)
        {
            _ = Task.Run(() => Diagnostics.Log("scan", ex.HResult));
            await ShowInfo(L.Text("scan.failedTitle"), ex.ToString());
            return;
        }
        finally
        {
            _autoScan = null;
            if (_state.Busy) SetBusy(null);
        }

        await RefreshPreview();
    }

    private Task<PickFolderResult> PickFolderAsync() =>
        new FolderPicker(_window.AppWindow.Id) { SuggestedStartLocation = PickerLocationId.ComputerFolder }
            .PickSingleFolderAsync().AsTask();

    private void OnGameSelected(string? root)
    {
        if (root == _state.Selected) return;
        _state.Selected = root;
        _state.Mode = PreviewMode.Clean;
        _state.Rules = [];
        _previewError = null;
        if (root is not null && !_state.Busy) _ = RefreshPreview();
        else Refresh();
    }

    private async Task RefreshPreview()
    {
        if (_state.Busy || _state.Selected is null) return;

        _state.Rules = [];
        _previewError = null;
        _ = Task.Run(() => Diagnostics.Log("preview"));
        SetBusy("review.loading");
        try
        {
            var result = await _backend.Run(_state.Mode.Command, _state.Selected, _reporter, _lifetime.Token);
            if (result.Succeeded) _state.Rules = await Task.Run(() => ProtocolData.RuleGroups(result.Data));
            else _previewError = "review.dryRunFailedTitle";
        }
        catch (Exception ex)
        {
            _ = Task.Run(() => Diagnostics.Log("preview", ex.HResult));
            _previewError = "review.dryRunFailedTitle";
        }
        finally
        {
            SetBusy(null);
        }
    }
}
