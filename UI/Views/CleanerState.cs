using System.ComponentModel;
using Microsoft.UI.Xaml;

namespace UI;

public sealed class CleanerState
{
    public bool Busy { get; set; }

    public List<InstallInfo> Installs { get; set; } = [];
    public string? Selected { get; set; }
    public List<RuleGroup> Rules { get; set; } = [];

    public IEnumerable<FileItem> SelectedFiles => Rules.SelectMany(r => r.Files).Where(f => f.Selected);
    public bool HasSelection => SelectedFiles.Any();
    public int SelectedCount => SelectedFiles.Count();
    public long SelectedBytes => SelectedFiles.Sum(f => f.Size);
}

[WinRT.GeneratedBindableCustomProperty]
public sealed partial class RuleGroup : INotifyPropertyChanged
{
    private readonly List<FileItem> _files = [];
    private bool _updating;

    public required string Id { get; init; }
    public string[] Params { get; init; } = [];

    public required List<FileItem> Files
    {
        get => _files;
        init
        {
            _files = value;
            foreach (var f in value)
                f.PropertyChanged += (_, e) =>
                {
                    if (!_updating && e.PropertyName == nameof(FileItem.Selected))
                        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
                };
        }
    }

    public bool? Selected
    {
        get
        {
            if (Files.Count == 0) return true;
            var selected = Files[0].Selected;
            foreach (var file in Files)
                if (file.Selected != selected)
                    return null;
            return selected;
        }
        set
        {
            if (value is not { } selected) return;
            _updating = true;
            foreach (var f in Files) f.Selected = selected;
            _updating = false;
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
        }
    }

    public string Title => Params.Length > 0 && Id is "duplicates" or "updateDuplicate" or "hardlinks"
        ? $"{Path.GetFileName(Params[0])} · {L.Rule(Id, "title")}"
        : L.Rule(Id, "title");
    public string Note => L.Rule(Id, "note", Params);
    public Visibility NoteVisibility => Note.Length > 0 ? Visibility.Visible : Visibility.Collapsed;

    public string Summary => L.Format("rules.groupSummary", Files.Count,
        FileItem.FormatBytes(Files.Sum(f => f.Size)));

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void RefreshTexts()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(string.Empty));
    }
}

[WinRT.GeneratedBindableCustomProperty]
public sealed partial class FileItem : INotifyPropertyChanged
{
    private static readonly string[] ByteUnits = ["B", "KB", "MB", "GB", "TB"];
    private bool _selected;
    public required string Path { get; init; }
    public long Size { get; init; }

    public bool Selected
    {
        get => _selected;
        set
        {
            if (_selected == value) return;
            _selected = value;
            PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(Selected)));
        }
    }

    public string SizeText => FormatBytes(Size);
    public string TooltipText => L.Format("rules.fileTooltip", Path, SizeText, Size.ToString("N0"));

    public event PropertyChangedEventHandler? PropertyChanged;

    internal void RefreshTexts()
    {
        PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(nameof(TooltipText)));
    }

    internal static string FormatBytes(long bytes)
    {
        var unit = 0;
        var value = (double)bytes;
        while (value >= 1024 && unit < ByteUnits.Length - 1)
        {
            value /= 1024;
            unit++;
        }

        return $"{value:0.#} {ByteUnits[unit]}";
    }
}
