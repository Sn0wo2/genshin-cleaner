using Windows.Storage.Pickers;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using UI.Utils;
using UI.Views;
using WinRT.Interop;

namespace UI;

public sealed partial class MainPage : Page
{
    private static readonly string BackendPath = Path.Combine(AppContext.BaseDirectory, "genshin-cleaner-backend.exe");
    private readonly Backend _backend = new(BackendPath);
    private readonly CleanerState _state = new();
    private string? _previewError;
    private string? _busyKey;

    public MainPage()
    {
        InitializeComponent();
        DataContext = Loc.Instance;
        foreach (var menu in new[] { MoveMenu, RestoreMenu })
            foreach (var item in ((MenuFlyout)menu.Flyout).Items)
                item.DataContext = Loc.Instance;

        LanguageSelect.ItemsSource = L.Languages;
        LanguageSelect.SelectedValue = L.CurrentLocale;

        Loaded += OnPageLoaded;

        L.LanguageChanged += (_, _) =>
        {
            if (ScanStatus.Visibility == Visibility.Visible) ScanStatus.Text = L.Text("scan.noneBody");
            Render();
        };
    }

    private async void OnPageLoaded(object sender, RoutedEventArgs e)
    {
        Loaded -= OnPageLoaded;
        await Task.Yield();
        if (!IsLoaded) return;

        if (!L.DisclaimerAccepted)
            await Dialogs.ShowDisclaimer(XamlRoot, countdown: true);

        if (await _backend.CheckUpdate() is not { Update: { Url: { Scheme: "https", Host: "github.com" } url } update } release ||
            !IsLoaded) return;

        UpdateButton.Click += async (_, _) =>
            await Dialogs.ShowUpdate(XamlRoot, release.LatestVersion, update.Notes, url);
        UpdateButton.Visibility = Visibility.Visible;
    }

    private async void OnAboutClick(object sender, RoutedEventArgs e)
    {
        await Dialogs.ShowDisclaimer(XamlRoot, countdown: false);
    }

    private void OnLanguageChanged(object sender, SelectionChangedEventArgs e)
    {
        if (LanguageSelect.SelectedItem is L.Language language) L.SetLanguage(language.Locale);
    }

    private void OnRulesSelectionChanged(object? sender, EventArgs e)
    {
        UpdateSummary();
    }

    private void OnSelectAllClick(object sender, RoutedEventArgs e)
    {
        var selected = SelectAll.IsChecked == true;
        foreach (var g in _state.Rules)
            if (g.CanSelectAll) g.Selected = selected;
        UpdateSummary();
    }

    private async void OnScanClick(object sender, RoutedEventArgs e) => await Scan(browse: false);

    private async void OnBrowseClick(object sender, RoutedEventArgs e) => await Scan(browse: true);

    private void OnBackClick(object sender, RoutedEventArgs e)
    {
        if (_state.Busy) return;
        GameSelect.SelectedIndex = -1;
    }

    private void OnRefreshClick(object sender, RoutedEventArgs e)
    {
        _ = RefreshPreview();
    }

    private void OnPreviewModeClick(object sender, RoutedEventArgs e)
    {
        if (_state.Busy || _state.Selected is null) return;
        _state.Mode = PreviewMode.Modes[(string)((FrameworkElement)sender).Tag];
        _ = RefreshPreview();
    }

    private async void OnActClick(object sender, RoutedEventArgs e)
    {
        var actionStarted = false;
        var needsRefresh = false;
        try
        {
            if (_state is not { Busy: false, Selected: { } root } || !_state.HasSelection) return;

            var action = (string)((Button)sender).Tag;
            if (!_state.Mode.Allows(action)) return;

            var rules = _state.Rules;
            string? linkDir = null;
            if (action is "link" or "link-folder")
            {
                var folder = await PickFolderAsync();
                if (folder is null) return;
                linkDir = folder.Path;
            }

            var files = _state.SelectedFiles.Select(f => f.Path).ToList();
            var count = files.Count;
            var bytes = DisplayFormat.Bytes(_state.SelectedBytes);

            if (!await Dialogs.ConfirmAction(XamlRoot, action, root, count, bytes, linkDir)) return;
            if (_state.Busy || !ReferenceEquals(rules, _state.Rules)) return;

            actionStarted = needsRefresh = true;
            SetBusy(action + ".progress");
            var result = await _backend.Act(action, root, files, linkDir, NewUiProgress());
            needsRefresh = result.Status is not 201;

            var outcome = result.Succeeded ? ProtocolData.DeleteFrom(result.Data) : null;
            if (result.Partial && await Dialogs.ConfirmElevation(XamlRoot, action, outcome?.Failed.Length ?? 0))
            {
                if (await _backend.ElevatedAct(action, root, files, linkDir) is { } elevated)
                {
                    result = elevated;
                    outcome = result.Succeeded ? ProtocolData.DeleteFrom(result.Data) : null;
                }
            }

            if (result.Succeeded)
            {
                var failed = outcome?.Failed ?? [];
                if (result.Partial)
                    await Dialogs.ShowInfo(XamlRoot, L.Text(action + ".partialTitle"),
                        result.Msg + DisplayFormat.Failures(failed));
                else
                    await Dialogs.ShowInfo(XamlRoot, L.Text(action + ".doneTitle"),
                        L.Format(action + ".doneBody", outcome?.DoneItems ?? 0, count,
                            DisplayFormat.Bytes(outcome?.FreedBytes ?? 0), bytes));

                _state.RemoveCompleted(files, failed);
                needsRefresh = false;
            }
            else
            {
                await Dialogs.ShowInfo(XamlRoot, L.Text(action + ".failedTitle"), result.Msg);
            }
        }
        catch (Exception ex)
        {
            await Dialogs.ShowInfo(XamlRoot, L.Text("error.title"), ex.ToString());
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

    private async Task Scan(bool browse)
    {
        if (_state.Busy) return;
        try
        {
            if (!browse && !File.Exists(BackendPath))
            {
                await Dialogs.ShowInfo(XamlRoot, L.Text("scan.backendMissingTitle"), L.Text("scan.backendMissingBody"));
                return;
            }

            SetBusy("scan.progress");
            if (!browse)
            {
                GameSelect.SelectedIndex = -1;
                ScanStatus.Visibility = Visibility.Collapsed;
            }

            while (true)
            {
                var folder = browse ? await PickFolderAsync() : null;
                if (browse && folder is null) return;

                var result = await _backend.List(folder?.Path, NewUiProgress());
                if (!result.Succeeded)
                {
                    await Dialogs.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), result.Msg);
                    return;
                }

                var found = ProtocolData.InstallsFrom(result.Data);
                if (found.Count > 0)
                {
                    var roots = StringComparer.OrdinalIgnoreCase;
                    _state.Installs = browse
                        ? _state.Installs.Concat(found).DistinctBy(i => i.Root, roots).ToList()
                        : found;
                    GameSelect.SelectedIndex = -1;
                    GameSelect.ItemsSource = _state.Installs;
                    GameSelect.SelectedIndex = browse
                        ? _state.Installs.FindIndex(i => roots.Equals(i.Root, found[0].Root))
                        : found.Count == 1 ? 0 : -1;
                    break;
                }

                if (browse)
                {
                    await Dialogs.ShowInfo(XamlRoot, L.Text("scan.failedTitle"),
                        L.Text("scan.noneBody") + DisplayFormat.Failures(ProtocolData.FailedFrom(result.Data)));
                    return;
                }

                ScanStatus.Text = L.Text("scan.noneBody");
                ScanStatus.Visibility = Visibility.Visible;
                browse = true;
            }
        }
        catch (Exception ex)
        {
            await Dialogs.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), ex.ToString());
            return;
        }
        finally
        {
            if (_state.Busy) SetBusy(null);
        }

        await RefreshPreview();
    }

    private async Task<Windows.Storage.StorageFolder?> PickFolderAsync()
    {
        var picker = new FolderPicker { SuggestedStartLocation = PickerLocationId.ComputerFolder };
        picker.FileTypeFilter.Add("*");
        InitializeWithWindow.Initialize(picker, WindowNative.GetWindowHandle(App.MainWindow!));
        return await picker.PickSingleFolderAsync();
    }

    private void OnGameSelected(object sender, SelectionChangedEventArgs e)
    {
        var root = (GameSelect.SelectedItem as InstallInfo)?.Root;
        if (root == _state.Selected) return;
        _state.Selected = root;
        _state.Mode = PreviewMode.Clean;
        _state.Rules = [];
        _previewError = null;
        if (root is not null && !_state.Busy) _ = RefreshPreview();
        else Render();
    }

    private async Task RefreshPreview()
    {
        if (_state.Busy || _state.Selected is null) return;

        _state.Rules = [];
        _previewError = null;
        SetBusy("review.loading");
        try
        {
            var result = await _backend.Preview(_state.Mode.Command, _state.Selected, NewUiProgress());
            if (result.Succeeded) _state.Rules = ProtocolData.RuleGroups(result.Data);
            else _previewError = "review.dryRunFailedTitle";
        }
        catch (Exception)
        {
            _previewError = "review.dryRunFailedTitle";
        }
        finally
        {
            SetBusy(null);
        }
    }

    private IProgress<Progress> NewUiProgress()
    {
        return new Progress<Progress>(p =>
        {
            if (_busyKey is null) return;
            var fraction = p.BytesTotal > 0 ? (double)p.BytesDone / p.BytesTotal
                : p.FilesTotal > 0 ? (double)p.FilesDone / p.FilesTotal : (double?)null;
            if (fraction is { } value)
            {
                BusyBar.IsIndeterminate = false;
                BusyBar.Value = Math.Clamp(value, 0, 1);
            }

            var text = L.Text(_busyKey);
            BusyMsg.Text = fraction is not null
                ? $"{text}\n{p.FilesDone}/{p.FilesTotal} · {DisplayFormat.Bytes(p.BytesDone)}/{DisplayFormat.Bytes(p.BytesTotal)}"
                : text;
        });
    }

    private void SetBusy(string? msgKey)
    {
        _state.Busy = msgKey is not null;
        _busyKey = msgKey;
        if (msgKey is not null) BusyMsg.Text = L.Text(msgKey);
        BusyBar.IsIndeterminate = true;
        BusyBar.Value = 0;
        Render();
    }

    private void Render()
    {
        Rules.Show(_state);
        StartScanButton.IsEnabled = StartBrowseButton.IsEnabled = BrowseButton.IsEnabled =
            GameSelect.IsEnabled = RescanButton.IsEnabled = RefreshButton.IsEnabled =
                Rules.IsEnabled = !_state.Busy;
        UpdateSummary();

        StartPanel.Visibility = !_state.Busy && _state.Installs.Count == 0
            ? Visibility.Visible
            : Visibility.Collapsed;
        InstallPanel.Visibility = _state.Installs.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        BusyPanel.Visibility = _state.Busy ? Visibility.Visible : Visibility.Collapsed;
        ReviewPanel.Visibility = !_state.Busy && _state.Rules.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        BackButton.Visibility = ReviewPanel.Visibility;

        var action = _state.Mode.Action;
        var clean = _state.Mode == PreviewMode.Clean;
        var unlock = _state.Mode == PreviewMode.Unlock;
        ReviewTitle.Text = L.Text(clean ? "review.title" : action + ".previewTitle");
        ReviewSubtitle.Text = L.Text(clean ? "review.subtitle" : action + ".previewSubtitle");
        var empty = action + ".empty";
        foreach (Control button in Operations.Children) button.IsEnabled = !_state.Busy;
        Operations.Visibility = _state.Selected is not null ? Visibility.Visible : Visibility.Collapsed;

        LockButtonText.Text = L.Text(unlock ? "review.unstub" : "review.stub");
        LockButton.Tag = unlock ? "unstub" : "stub";
        LockButton.Visibility = clean || unlock
            ? ReviewPanel.Visibility
            : Visibility.Collapsed;
        DeleteButton.Visibility = clean ? ReviewPanel.Visibility : Visibility.Collapsed;

        var operation = clean || unlock ? "link" : action;
        OperationIcon.Glyph = _state.Mode.Glyph;
        LinkButtonText.Text = L.Text(operation + ".primary");
        LinkButton.Tag = operation;
        LinkButton.Visibility = !unlock
            ? ReviewPanel.Visibility
            : Visibility.Collapsed;

        EmptyPanel.Visibility = !_state.Busy && _state.Installs.Count > 0 && _state.Rules.Count == 0
            ? Visibility.Visible
            : Visibility.Collapsed;
        if (EmptyPanel.Visibility == Visibility.Visible)
        {
            var picked = _state.Selected is not null;
            EmptyTitle.Text = picked ? ReviewTitle.Text : "";
            EmptyMsg.Text = L.Text(picked ? _previewError ?? empty : "install.pick");
            EmptyButton.Content = L.Text("review.refresh");
            EmptyButton.Visibility = picked ? Visibility.Visible : Visibility.Collapsed;
        }
    }

    private void UpdateSummary()
    {
        var summary = _state.SelectionSummary();
        SelectAll.Content = L.Text(summary.Standard != summary.Total ? "review.selectSafe" : "review.selectAll");
        SelectAll.Visibility = summary.Standard == 0 ? Visibility.Collapsed : Visibility.Visible;
        SelectAll.IsChecked = summary.SelectedStandard == 0 ? false : summary.SelectedStandard == summary.Standard ? true : null;
        SummaryText.Text = summary.Total == 0
            ? ""
            : L.Format(_state.Mode.SummaryKey, summary.Selected, summary.Total,
                DisplayFormat.Bytes(summary.SelectedBytes), DisplayFormat.Bytes(summary.TotalBytes));
        LockButton.IsEnabled = DeleteButton.IsEnabled = LinkButton.IsEnabled =
            !_state.Busy && summary.Selected > 0;
    }
}
