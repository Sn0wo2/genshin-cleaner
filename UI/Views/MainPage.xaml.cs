using Windows.Storage.Pickers;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using UI.Views;
using WinRT.Interop;

namespace UI;

public sealed partial class MainPage : Page
{
    private enum PreviewMode
    {
        Clean,
        Unlock,
        Link,
        Folders,
        Unlink,
        Compress,
        Decompress,
        Dedupe,
        Detach
    }

    private static readonly string BackendPath = Path.Combine(AppContext.BaseDirectory, "genshin-cleaner-backend.exe");
    private readonly Backend _backend = new(BackendPath);
    private readonly CleanerState _state = new();
    private PreviewMode _mode = PreviewMode.Clean;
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
        if (L.DisclaimerAccepted) return;

        await Dialogs.ShowDisclaimer(XamlRoot, countdown: true);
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
            if (g.Id != "updateDuplicate") g.Selected = selected;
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
        _mode = Enum.Parse<PreviewMode>((string)((FrameworkElement)sender).Tag);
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
            var allowed = action switch
            {
                "stub" => _mode == PreviewMode.Clean,
                "unstub" => _mode == PreviewMode.Unlock,
                "delete" => _mode == PreviewMode.Clean,
                "link" => _mode is PreviewMode.Clean or PreviewMode.Link,
                "link-folder" => _mode == PreviewMode.Folders,
                "compress" => _mode == PreviewMode.Compress,
                "dedupe" => _mode == PreviewMode.Dedupe,
                "detach" => _mode == PreviewMode.Detach,
                "decompress" => _mode == PreviewMode.Decompress,
                "unlink" => _mode == PreviewMode.Unlink,
                _ => false
            };
            if (!allowed) return;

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
            var bytes = FileItem.FormatBytes(_state.SelectedBytes);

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
                        result.Msg + FormatFailures(failed));
                else
                    await Dialogs.ShowInfo(XamlRoot, L.Text(action + ".doneTitle"),
                        L.Format(action + ".doneBody", outcome?.DoneItems ?? 0, count,
                            FileItem.FormatBytes(outcome?.FreedBytes ?? 0), bytes));

                var completedPaths = files.ToHashSet(StringComparer.OrdinalIgnoreCase);
                completedPaths.ExceptWith(failed.Where(f => f.Path is not null).Select(f => f.Path!));
                _state.Rules = _state.Rules.Select(g =>
                {
                    var remaining = g.Files.Where(f => !completedPaths.Contains(f.Path)).ToList();
                    return remaining.Count == g.Files.Count ? g : new RuleGroup
                    {
                        Id = g.Id,
                        Params = g.Params,
                        Files = remaining.Select(f => new FileItem { Path = f.Path, Size = f.Size, Selected = f.Selected }).ToList()
                    };
                }).Where(g => g.Files.Count > 0).ToList();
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
                        L.Text("scan.noneBody") + FormatFailures(ProtocolData.FailedFrom(result.Data)));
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
        _mode = PreviewMode.Clean;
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
            var result = await _backend.Preview(_mode switch
            {
                PreviewMode.Folders => "folders",
                PreviewMode.Compress => "compressible",
                PreviewMode.Dedupe => "duplicates",
                PreviewMode.Detach => "hardlinks",
                PreviewMode.Decompress => "compressed",
                PreviewMode.Unlink => "linked",
                PreviewMode.Unlock => "stubs",
                _ => "dry"
            }, _state.Selected, NewUiProgress());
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
                ? $"{text}\n{p.FilesDone}/{p.FilesTotal} · {FileItem.FormatBytes(p.BytesDone)}/{FileItem.FormatBytes(p.BytesTotal)}"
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

        var action = _mode switch
        {
            PreviewMode.Unlock => "unstub",
            PreviewMode.Link => "link",
            PreviewMode.Folders => "link-folder",
            PreviewMode.Unlink => "unlink",
            PreviewMode.Compress => "compress",
            PreviewMode.Dedupe => "dedupe",
            PreviewMode.Detach => "detach",
            PreviewMode.Decompress => "decompress",
            _ => "review"
        };
        ReviewTitle.Text = L.Text(_mode == PreviewMode.Clean ? "review.title" : action + ".previewTitle");
        ReviewSubtitle.Text = L.Text(_mode == PreviewMode.Clean ? "review.subtitle" : action + ".previewSubtitle");
        var empty = action + ".empty";
        foreach (Control button in Operations.Children) button.IsEnabled = !_state.Busy;
        Operations.Visibility = _state.Selected is not null ? Visibility.Visible : Visibility.Collapsed;

        var unlock = _mode == PreviewMode.Unlock;
        LockButtonText.Text = L.Text(unlock ? "review.unstub" : "review.stub");
        LockButton.Tag = unlock ? "unstub" : "stub";
        LockButton.Visibility = _mode is PreviewMode.Clean or PreviewMode.Unlock
            ? ReviewPanel.Visibility
            : Visibility.Collapsed;
        DeleteButton.Visibility = _mode == PreviewMode.Clean ? ReviewPanel.Visibility : Visibility.Collapsed;

        var operation = _mode is PreviewMode.Clean or PreviewMode.Unlock ? "link" : action;
        OperationIcon.Glyph = _mode switch
        {
            PreviewMode.Detach or PreviewMode.Unlink or PreviewMode.Decompress => "\uE7A7",
            PreviewMode.Compress => "\uE8B7",
            PreviewMode.Dedupe => "\uE8C8",
            _ => "\uE71B"
        };
        LinkButtonText.Text = L.Text(operation + ".primary");
        LinkButton.Tag = operation;
        LinkButton.Visibility = _mode != PreviewMode.Unlock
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

    private static string FormatFailures(ProtocolData.Failure[] failures)
    {
        if (failures.Length == 0) return "";
        var lines = failures.Take(5).Select(f => f.Path is null ? f.Reason : f.Path + ": " + f.Reason);
        return "\n" + string.Join("\n", lines) + (failures.Length > 5 ? "\n…" : "");
    }

    private void UpdateSummary()
    {
        var standard = 0;
        var selectedStandard = 0;
        var total = 0;
        var selected = 0;
        long totalBytes = 0;
        long selectedBytes = 0;
        checked
        {
            foreach (var group in _state.Rules)
            {
                total += group.Files.Count;
                if (group.Id != "updateDuplicate") standard += group.Files.Count;
                foreach (var file in group.Files)
                {
                    totalBytes += file.Size;
                    if (!file.Selected) continue;
                    selected++;
                    if (group.Id != "updateDuplicate") selectedStandard++;
                    selectedBytes += file.Size;
                }
            }
        }

        SelectAll.Content = L.Text(standard != total ? "review.selectSafe" : "review.selectAll");
        SelectAll.Visibility = standard == 0 ? Visibility.Collapsed : Visibility.Visible;
        SelectAll.IsChecked = selectedStandard == 0 ? false : selectedStandard == standard ? true : null;
        SummaryText.Text = total == 0
            ? ""
            : L.Format(_mode switch
                {
                    PreviewMode.Dedupe => "rules.dedupeSummary",
                    PreviewMode.Detach => "rules.detachSummary",
                    _ => "rules.selectionSummary"
                },
                selected, total,
                FileItem.FormatBytes(selectedBytes), FileItem.FormatBytes(totalBytes));
        LockButton.IsEnabled = DeleteButton.IsEnabled = LinkButton.IsEnabled =
            !_state.Busy && selected > 0;
    }
}
