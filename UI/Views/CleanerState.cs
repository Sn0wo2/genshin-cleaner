using UI.Utils;

namespace UI;

internal sealed record PreviewMode(string Group, string Command, string Action, string Glyph = "\uE71B",
    string SummaryKey = "rules.selectionSummary")
{
    internal static readonly PreviewMode Clean = new("Clean", "dry", "delete");

    internal static readonly IReadOnlyDictionary<string, PreviewMode> Modes = new Dictionary<string, PreviewMode>
    {
        ["Clean"] = Clean,
        ["Lock"] = new("Lock", "dry", "stub", "\uE72E"),
        ["Unlock"] = new("Lock", "stubs", "unstub", "\uE785"),
        ["Link"] = new("Link", "dry", "link"),
        ["Folders"] = new("Link", "folders", "link-folder"),
        ["Unlink"] = new("Link", "linked", "unlink", "\uE7A7"),
        ["Compress"] = new("Compress", "compressible", "compress", "\uE8B7"),
        ["Decompress"] = new("Compress", "compressed", "decompress", "\uE7A7"),
        ["Dedupe"] = new("Dedupe", "duplicates", "dedupe", "\uE8C8", "rules.dedupeSummary"),
        ["Detach"] = new("Dedupe", "hardlinks", "detach", "\uE7A7", "rules.detachSummary")
    };
}

public sealed class CleanerState
{
    internal PreviewMode Mode { get; set; } = PreviewMode.Clean;
    public bool Busy { get; set; }

    public List<InstallInfo> Installs { get; set; } = [];
    public string? Selected { get; set; }
    public List<RuleGroup> Rules { get; set; } = [];

    public IEnumerable<FileItem> SelectedFiles => Rules.SelectMany(r => r.Files).Where(f => f.Selected);
    public bool HasSelection => SelectedFiles.Any();
    public int SelectedCount => SelectedFiles.Count();
    public long SelectedBytes => SelectedFiles.Sum(f => f.Size);

    internal void RemoveCompleted(IEnumerable<string> files, ProtocolData.Failure[] failed)
    {
        var completedPaths = files.ToHashSet(StringComparer.OrdinalIgnoreCase);
        completedPaths.ExceptWith(failed.Where(f => f.Path is not null).Select(f => f.Path!));
        Rules = Rules.Select(g =>
        {
            var remaining = g.Files.Where(f => !completedPaths.Contains(f.Path)).ToList();
            return remaining.Count == g.Files.Count ? g : new RuleGroup
            {
                Id = g.Id,
                Params = g.Params,
                Expanded = g.Expanded,
                Files = remaining
            };
        }).Where(g => g.Files.Count > 0).ToList();
    }

    internal (int Total, int Selected, int Standard, int SelectedStandard, long TotalBytes, long SelectedBytes) SelectionSummary()
    {
        var summary = (Total: 0, Selected: 0, Standard: 0, SelectedStandard: 0, TotalBytes: 0L, SelectedBytes: 0L);
        checked
        {
            foreach (var group in Rules)
            {
                summary.Total += group.Files.Count;
                if (group.CanSelectAll) summary.Standard += group.Files.Count;
                foreach (var file in group.Files)
                {
                    summary.TotalBytes += file.Size;
                    if (!file.Selected) continue;
                    summary.Selected++;
                    if (group.CanSelectAll) summary.SelectedStandard++;
                    summary.SelectedBytes += file.Size;
                }
            }
        }

        return summary;
    }
}

public sealed class RuleGroup
{
    internal bool Expanded { get; set; }
    internal bool CanSelectAll => Id != "updateDuplicate";

    public required string Id { get; init; }
    public string[] Params { get; init; } = [];

    public required List<FileItem> Files { get; init; }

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
            foreach (var file in Files) file.Selected = selected;
        }
    }

    public string Title => Params.Length > 0 && Id is "duplicates" or "updateDuplicate" or "hardlinks"
        ? $"{Path.GetFileName(Params[0])} · {L.Rule(Id, "title")}"
        : L.Rule(Id, "title");
    public string Note => L.Rule(Id, "note", Params);

    public string Summary => L.Format("rules.groupSummary", Files.Count,
        DisplayFormat.Bytes(Files.Sum(f => f.Size)));
}

public sealed class FileItem
{
    public required string Path { get; init; }
    public long Size { get; init; }

    public bool Selected { get; set; }

    public string SizeText => DisplayFormat.Bytes(Size);
    public string TooltipText => L.Format("rules.fileTooltip", Path, SizeText, Size.ToString("N0"));
}
