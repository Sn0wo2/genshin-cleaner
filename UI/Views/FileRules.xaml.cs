using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace UI;

public sealed partial class FileRules : UserControl
{
    public FileRules()
    {
        InitializeComponent();
        L.LanguageChanged += (_, _) =>
        {
            if (List.ItemsSource is not List<RuleGroup> groups) return;
            foreach (var g in groups)
            {
                g.RefreshTexts();
                foreach (var f in g.Files) f.RefreshTexts();
            }
        };
    }

    public event EventHandler? SelectionChanged;

    public void Show(CleanerState state)
    {
        if (!ReferenceEquals(List.ItemsSource, state.Rules)) List.ItemsSource = state.Rules;
    }

    private void OnSelectClick(object sender, RoutedEventArgs e)
    {
        SelectionChanged?.Invoke(this, EventArgs.Empty);
    }
}
