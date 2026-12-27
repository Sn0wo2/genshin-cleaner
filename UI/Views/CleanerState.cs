using UI.Utils;

namespace UI;

internal sealed record PreviewMode(string Command, string Action, string Glyph = "\uE71B",
    string SummaryKey = "rules.selectionSummary")
{
    internal static readonly PreviewMode Clean = new("dry", "delete", "\uE74D");
    internal static readonly PreviewMode Lock = new("dry", "stub", "\uE72E");
    internal static readonly PreviewMode Unlock = new("stubs", "unstub", "\uE785");
    internal static readonly PreviewMode[] Link =
        [new("dry", "link"), new("folders", "link-folder"), new("linked", "unlink", "\uE7A7")];
    internal static readonly PreviewMode[] Compress =
        [new("compressible", "compress", "\uE8B7"), new("compressed", "decompress", "\uE7A7")];
    internal static readonly PreviewMode[] Dedupe =
    [
        new("duplicates", "dedupe", "\uE8C8", "rules.dedupeSummary"),
        new("hardlinks", "detach", "\uE7A7", "rules.detachSummary")
    ];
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
        foreach (var failure in failed)
            if (failure.Path != null) completedPaths.Remove(failure.Path);
        var remaining = new List<RuleGroup>(Rules.Count);
        foreach (var group in Rules)
        {
            if (!group.Files.Exists(f => completedPaths.Contains(f.Path)))
            {
                remaining.Add(group);
                continue;
            }
            var keep = group.Files.FindAll(f => !completedPaths.Contains(f.Path));
            if (keep.Count != 0)
                remaining.Add(new RuleGroup { Id = group.Id, Params = group.Params, Expanded = group.Expanded, Files = keep });
        }
        Rules = remaining;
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
