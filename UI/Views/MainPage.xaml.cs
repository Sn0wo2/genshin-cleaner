using Windows.Storage.Pickers;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using WinRT.Interop;

namespace UI;

public sealed partial class MainPage : Page
{
    private enum PreviewMode
    {
        Clean,
        Unlock,
        Link,
        Unlink
    }

    private readonly Backend _backend = new(Path.Combine(AppContext.BaseDirectory, "genshin-cleaner-backend.exe"));
    private readonly CleanerState _state = new();
    private PreviewMode _mode = PreviewMode.Clean;
    private string? _emptyActionKey;

    private string? _emptyMsgKey;

    public MainPage()
    {
        InitializeComponent();
        DataContext = Loc.Instance;

        LanguageSelect.ItemsSource = L.Languages;
        LanguageSelect.SelectedValue = L.CurrentLocale;

        Loaded += OnPageLoaded;

        L.LanguageChanged += (_, _) =>
        {
            if (ScanStatus.Visibility == Visibility.Visible) ScanStatus.Text = L.Text("scan.noneBody");
            if (_emptyMsgKey is not null) EmptyMsg.Text = L.Text(_emptyMsgKey);
            if (_emptyActionKey is not null) EmptyButton.Content = L.Text(_emptyActionKey);
            UpdateSummary();
            SetState();
        };
    }

    private async void OnPageLoaded(object sender, RoutedEventArgs e)
    {
        if (L.DisclaimerAccepted) return;

        await ShowDisclaimerAsync(countdown: true);
    }

    private async void OnAboutClick(object sender, RoutedEventArgs e)
    {
        await ShowDisclaimerAsync(countdown: false);
    }

    private async Task ShowDisclaimerAsync(bool countdown)
    {
        var hint = new TextBlock
        {
            Style = (Style)Application.Current.Resources["CaptionTextBlockStyle"],
            Foreground = (Brush)Application.Current.Resources["TextFillColorSecondaryBrush"],
            TextWrapping = TextWrapping.Wrap
        };

        var dialog = new ContentDialog
        {
            Title = L.Text(countdown ? "disclaimer.title" : "about.title"),
            Content = new ScrollViewer
            {
                MaxHeight = 480,
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                Content = new StackPanel
                {
                    Spacing = 12,
                    Children = { Markdown.Build(L.Text("disclaimer.body")), hint }
                }
            },
            PrimaryButtonText = L.Text("disclaimer.accept"),
            IsPrimaryButtonEnabled = !countdown,
            DefaultButton = ContentDialogButton.Primary,
            XamlRoot = XamlRoot
        };

        if (countdown)
        {
            var remaining = 5;
            hint.Text = L.Format("disclaimer.countdown", remaining);
            var timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
            timer.Tick += (_, _) =>
            {
                remaining--;
                if (remaining > 0)
                {
                    hint.Text = L.Format("disclaimer.countdown", remaining);
                    return;
                }

                timer.Stop();
                dialog.IsPrimaryButtonEnabled = true;
                hint.Text = "";
            };
            timer.Start();
        }

        await dialog.ShowAsync();
        L.AcceptDisclaimer();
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
        foreach (var g in _state.Rules) g.Selected = selected;
        UpdateSummary();
    }

    private async void OnScanClick(object sender, RoutedEventArgs e)
    {
        try
        {
            if (_state.Busy) return;
            if (!File.Exists(Path.Combine(AppContext.BaseDirectory, "genshin-cleaner-backend.exe")))
            {
                await Utils.ShowInfo(XamlRoot, L.Text("scan.backendMissingTitle"), L.Text("scan.backendMissingBody"));
                return;
            }

            _state.Selected = null;
            _mode = PreviewMode.Clean;
            _state.Rules = [];
            Rules.Show(_state);
            UpdateSummary();
            ScanStatus.Visibility = Visibility.Collapsed;
            SetBusy(true, "scan.progress");

            var result = await _backend.List(null, NewUiProgress());
            SetBusy(false);

            if (!result.Succeeded)
            {
                if (_state.Installs.Count > 0) ShowEmpty("install.pick", null);
                await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), result.Msg);
                return;
            }

            var installs = ProtocolData.InstallsFrom(result.Data);
            if (installs.Count > 0)
            {
                _state.Installs = installs;
                ShowEmpty("install.pick", null);
                GameSelect.ItemsSource = _state.Installs;
                GameSelect.SelectedIndex = installs.Count == 1 ? 0 : -1;
                return;
            }

            ScanStatus.Text = L.Text("scan.noneBody");
            ScanStatus.Visibility = Visibility.Visible;
            await BrowseAsync();
        }
        catch (Exception ex)
        {
            SetBusy(false);
            await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), ex.ToString());
        }
    }

    private void OnBackClick(object sender, RoutedEventArgs e)
    {
        if (_state.Busy) return;
        _state.Selected = null;
        _mode = PreviewMode.Clean;
        _state.Rules = [];
        Rules.Show(_state);
        UpdateSummary();
        GameSelect.SelectedIndex = -1;
        ShowEmpty("install.pick", null);
        SetState();
    }

    private void OnRefreshClick(object sender, RoutedEventArgs e)
    {
        _ = RefreshPreview();
    }

    private void OnPreviewModeClick(object sender, RoutedEventArgs e)
    {
        if (_state.Busy || _state.Selected is null) return;
        _mode = _mode switch
        {
            PreviewMode.Unlock => PreviewMode.Link,
            PreviewMode.Link => PreviewMode.Unlink,
            PreviewMode.Unlink => PreviewMode.Clean,
            _ => PreviewMode.Unlock
        };
        _ = RefreshPreview();
    }

    private async void OnActClick(object sender, RoutedEventArgs e)
    {
        var needsRefresh = false;
        try
        {
            if (_state is not { Busy: false, Selected: not null } || !_state.HasSelection) return;

            var action = (string)((Button)sender).Tag;
            var allowed = action switch
            {
                "stub" => _mode == PreviewMode.Clean,
                "unstub" => _mode == PreviewMode.Unlock,
                "delete" => _mode == PreviewMode.Clean,
                "link" => _mode is PreviewMode.Clean or PreviewMode.Link,
                "unlink" => _mode == PreviewMode.Unlink,
                _ => false
            };
            if (!allowed) return;

            string? linkDir = null;
            if (action == "link")
            {
                var folder = await PickFolderAsync();
                if (folder is null) return;
                linkDir = folder.Path;
            }

            var root = _state.Selected;
            var files = _state.SelectedFiles.Select(f => f.Path).ToList();
            var count = files.Count;
            var bytes = Utils.FormatBytes(_state.SelectedBytes);

            var confirm = new ContentDialog
            {
                Title = L.Text(action + ".confirmTitle"),
                Content = new StackPanel
                {
                    Spacing = 8,
                    Children =
                    {
                        new TextBlock
                        {
                            Text = root,
                            FontWeight = FontWeights.Medium,
                            TextTrimming = TextTrimming.CharacterEllipsis
                        },
                        new TextBlock
                        {
                            Text = L.Format(action + ".confirmBody", count, bytes, linkDir ?? ""),
                            TextWrapping = TextWrapping.Wrap,
                            Opacity = 0.8
                        }
                    }
                },
                PrimaryButtonText = L.Text(action + ".primary"),
                CloseButtonText = L.Text("dialog.cancel"),
                DefaultButton = ContentDialogButton.Primary,
                XamlRoot = XamlRoot
            };

            if (action == "delete")
            {
                var resources = Application.Current.Resources;
                confirm.Resources["AccentButtonBackground"] = resources["DangerButtonBackground"];
                confirm.Resources["AccentButtonBackgroundPointerOver"] = resources["DangerButtonBackgroundPointerOver"];
                confirm.Resources["AccentButtonBackgroundPressed"] = resources["DangerButtonBackgroundPressed"];
            }

            if (await confirm.ShowAsync() != ContentDialogResult.Primary) return;

            SetBusy(true, action + ".progress");
            needsRefresh = true;
            var result = await _backend.Act(action, root, files, linkDir,
                NewUiProgress());
            needsRefresh = result.Status is not 201;

            if (result.Partial && await new ContentDialog
                {
                    Title = L.Text(action + ".elevateTitle"),
                    Content = L.Format(action + ".elevateBody",
                        ProtocolData.DeleteFrom(result.Data)?.Failed.Length ?? 0),
                    PrimaryButtonText = L.Text(action + ".elevatePrimary"),
                    CloseButtonText = L.Text("dialog.cancel"),
                    DefaultButton = ContentDialogButton.Primary,
                    XamlRoot = XamlRoot
                }.ShowAsync() == ContentDialogResult.Primary)
            {
                result = await _backend.ElevatedAct(action, root, files, linkDir) ?? result;
            }

            if (result.Succeeded)
            {
                var outcome = ProtocolData.DeleteFrom(result.Data);
                var failed = outcome?.Failed ?? [];
                if (result.Partial)
                    await Utils.ShowInfo(XamlRoot, L.Text(action + ".partialTitle"),
                        result.Msg + FormatFailures(failed));
                else
                    await Utils.ShowInfo(XamlRoot, L.Text(action + ".doneTitle"),
                        L.Format(action + ".doneBody", outcome?.DoneItems ?? 0, count,
                            Utils.FormatBytes(outcome?.FreedBytes ?? 0), bytes));

                var completedPaths = files.ToHashSet(StringComparer.OrdinalIgnoreCase);
                completedPaths.ExceptWith(failed.Where(f => f.Path is not null).Select(f => f.Path!));
                _state.Rules = _state.Rules
                    .Select(g => new RuleGroup
                    {
                        Id = g.Id,
                        Params = g.Params,
                        Files = g.Files
                            .Where(f => !completedPaths.Contains(f.Path))
                            .ToList()
                    })
                    .Where(g => g.Files.Count > 0)
                    .ToList();
                Rules.Show(_state);
                if (_state.Rules.Count == 0)
                    ShowEmpty(EmptyKey, "review.refresh");
                SetBusy(false);
            }
            else
            {
                FinishFailedAct(needsRefresh);
                await Utils.ShowInfo(XamlRoot, L.Text(action + ".failedTitle"), result.Msg);
            }
        }
        catch (Exception ex)
        {
            FinishFailedAct(needsRefresh);
            await Utils.ShowInfo(XamlRoot, L.Text("error.title"), ex.ToString());
        }
    }

    private void FinishFailedAct(bool needsRefresh)
    {
        if (needsRefresh)
        {
            _state.Rules = [];
            Rules.Show(_state);
            ShowEmpty("review.refreshRequired", "review.refresh");
        }

        SetBusy(false);
    }

    private async void OnBrowseClick(object sender, RoutedEventArgs e)
    {
        try
        {
            await BrowseAsync();
        }
        catch (Exception ex)
        {
            SetBusy(false);
            await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), ex.ToString());
        }
    }

    private async Task BrowseAsync()
    {
        if (_state.Busy) return;
        var folder = await PickFolderAsync();
        if (folder is null) return;

        try
        {
            SetBusy(true, "scan.progress");
            var result = await _backend.List(folder.Path, NewUiProgress());
            SetBusy(false);

            if (!result.Succeeded)
            {
                await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), result.Msg);
                return;
            }

            var found = ProtocolData.InstallsFrom(result.Data);
            if (found.Count == 0)
            {
                await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"),
                    L.Text("scan.noneBody") + FormatFailures(ProtocolData.FailedFrom(result.Data)));
                return;
            }

            foreach (var install in found.Where(install =>
                         !_state.Installs.Any(i => i.Root.Equals(install.Root, StringComparison.OrdinalIgnoreCase))))
                _state.Installs.Add(install);

            GameSelect.ItemsSource = null;
            GameSelect.ItemsSource = _state.Installs;
            GameSelect.SelectedItem =
                _state.Installs.First(i => i.Root.Equals(found[0].Root, StringComparison.OrdinalIgnoreCase));
        }
        catch (Exception ex)
        {
            SetBusy(false);
            await Utils.ShowInfo(XamlRoot, L.Text("scan.failedTitle"), ex.ToString());
        }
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
        if (root is not null && !_state.Busy) _ = RefreshPreview();
    }

    private async Task RefreshPreview()
    {
        if (_state.Busy || _state.Selected is null) return;

        _state.Rules = [];
        Rules.Show(_state);
        UpdateSummary();
        SetBusy(true, "review.loading");

        var result = _mode == PreviewMode.Unlink
            ? await _backend.Linked(_state.Selected, NewUiProgress())
            : await _backend.DryRun(_state.Selected, NewUiProgress(),
                stubs: _mode == PreviewMode.Unlock);

        if (result.Succeeded)
        {
            _state.Rules = ProtocolData.RuleGroups(result.Data);
            Rules.Show(_state);
            if (_state.Rules.Count == 0)
                ShowEmpty(EmptyKey, "review.refresh");
        }
        else
        {
            ShowEmpty("review.dryRunFailedTitle", "review.refresh");
        }

        SetBusy(false);
        SetState();
    }

    private string EmptyKey => _mode switch
    {
        PreviewMode.Unlock => "unstub.empty",
        PreviewMode.Link => "link.empty",
        PreviewMode.Unlink => "unlink.empty",
        _ => "review.empty"
    };

    private string _busyText = "";

    // The backend reports mutation progress on stderr; the bar is
    // determinate once the first numbers arrive and stays indeterminate for
    // plain scans.
    private IProgress<Progress> NewUiProgress()
    {
        return new Progress<Progress>(p =>
        {
            if (p.BytesTotal > 0)
            {
                BusyBar.IsIndeterminate = false;
                BusyBar.Value = Math.Clamp((double)p.BytesDone / p.BytesTotal, 0, 1);
            }
            else if (p.FilesTotal > 0)
            {
                BusyBar.IsIndeterminate = false;
                BusyBar.Value = Math.Clamp((double)p.FilesDone / p.FilesTotal, 0, 1);
            }

            var detail = p.FilesTotal > 0 || p.BytesTotal > 0
                ? $"{p.FilesDone}/{p.FilesTotal} · {Utils.FormatBytes(p.BytesDone)}/{Utils.FormatBytes(p.BytesTotal)}"
                : "";
            BusyMsg.Text = detail.Length > 0 ? $"{_busyText}\n{detail}" : _busyText;
        });
    }

    private void SetBusy(bool busy, string? msgKey = null)
    {
        _state.Busy = busy;
        if (msgKey is not null)
        {
            _busyText = L.Text(msgKey);
            BusyMsg.Text = _busyText;
        }

        BusyBar.IsIndeterminate = true;
        BusyBar.Value = 0;

        StartScanButton.IsEnabled = !busy;
        StartBrowseButton.IsEnabled = !busy;
        BrowseButton.IsEnabled = !busy;
        GameSelect.IsEnabled = !busy;
        RescanButton.IsEnabled = !busy;
        RefreshButton.IsEnabled = !busy;
        Rules.IsEnabled = !busy;
        UpdateSummary();
        SetState();
    }

    private void SetState()
    {
        StartPanel.Visibility = !_state.Busy && _state.Installs.Count == 0
            ? Visibility.Visible
            : Visibility.Collapsed;
        InstallPanel.Visibility = _state.Installs.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        BusyPanel.Visibility = _state.Busy ? Visibility.Visible : Visibility.Collapsed;
        ReviewPanel.Visibility = !_state.Busy && _state.Rules.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        BackButton.Visibility = ReviewPanel.Visibility;

        ReviewTitle.Text = L.Text(_mode switch
        {
            PreviewMode.Unlock => "unstub.previewTitle",
            PreviewMode.Link => "link.previewTitle",
            PreviewMode.Unlink => "unlink.previewTitle",
            _ => "review.title"
        });
        ReviewSubtitle.Text = L.Text(_mode switch
        {
            PreviewMode.Unlock => "unstub.previewSubtitle",
            PreviewMode.Link => "link.previewSubtitle",
            PreviewMode.Unlink => "unlink.previewSubtitle",
            _ => "review.subtitle"
        });

        PreviewModeButton.Content = L.Text(_mode switch
        {
            PreviewMode.Clean => "unstub.previewTitle",
            PreviewMode.Unlock => "link.previewTitle",
            PreviewMode.Link => "unlink.previewTitle",
            _ => "review.previewAction"
        });
        PreviewModeButton.Visibility = !_state.Busy && _state.Selected is not null ? Visibility.Visible : Visibility.Collapsed;

        var unlock = _mode == PreviewMode.Unlock;
        LockButtonText.Text = L.Text(unlock ? "review.unstub" : "review.stub");
        LockButton.Tag = unlock ? "unstub" : "stub";
        LockButton.Visibility = _mode is PreviewMode.Clean or PreviewMode.Unlock
            ? ReviewPanel.Visibility
            : Visibility.Collapsed;
        DeleteButton.Visibility = _mode == PreviewMode.Clean ? ReviewPanel.Visibility : Visibility.Collapsed;

        var unlink = _mode == PreviewMode.Unlink;
        LinkButtonText.Text = L.Text(unlink ? "review.unlink" : "review.link");
        LinkButton.Tag = unlink ? "unlink" : "link";
        LinkButton.Visibility = _mode is PreviewMode.Clean or PreviewMode.Link or PreviewMode.Unlink
            ? ReviewPanel.Visibility
            : Visibility.Collapsed;

        EmptyPanel.Visibility = !_state.Busy && _state.Installs.Count > 0 && _state.Rules.Count == 0
            ? Visibility.Visible
            : Visibility.Collapsed;
    }

    private void ShowEmpty(string msgKey, string? actionKey)
    {
        _emptyMsgKey = msgKey;
        _emptyActionKey = actionKey;
        EmptyMsg.Text = L.Text(msgKey);
        EmptyButton.Content = actionKey is null ? null : L.Text(actionKey);
        EmptyButton.Visibility = actionKey is null ? Visibility.Collapsed : Visibility.Visible;
    }

    private static string FormatFailures(ProtocolData.Failure[] failures)
    {
        if (failures.Length == 0) return "";
        var lines = failures.Take(5).Select(f => f.Path is null ? f.Reason : f.Path + ": " + f.Reason);
        return "\n" + string.Join("\n", lines) + (failures.Length > 5 ? "\n…" : "");
    }

    private void UpdateSummary()
    {
        var total = _state.Rules.Sum(r => r.Files.Count);
        var selected = total == 0 ? 0 : _state.SelectedCount;
        SelectAll.IsChecked = selected == 0 ? false : selected == total ? true : null;
        SummaryText.Text = total == 0
            ? ""
            : L.Format("rules.selectionSummary",
                selected, total,
                Utils.FormatBytes(_state.SelectedBytes),
                Utils.FormatBytes(_state.Rules.Sum(r => r.Files.Sum(f => f.Size))));
        LockButton.IsEnabled = DeleteButton.IsEnabled = LinkButton.IsEnabled =
            !_state.Busy && selected > 0;
    }
}
