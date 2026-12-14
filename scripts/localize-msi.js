try {
  var installer = new ActiveXObject("WindowsInstaller.Installer")
  var base = installer.OpenDatabase(WScript.Arguments(0), 1)
  var english = installer.OpenDatabase(WScript.Arguments(1), 0)
  var transform = WScript.Arguments(1) + ".mst"
  english.GenerateTransform(base, transform)
  english.CreateTransformSummaryInfo(base, transform, 0, 0)

  var stream = installer.CreateRecord(2)
  stream.StringData(1) = "1033"
  stream.SetStream(2, transform)
  base.OpenView("INSERT INTO `_Storages` (`Name`, `Data`) VALUES (?, ?)").Execute(stream)
  var summary = base.SummaryInformation(1)
  summary.Property(7) = summary.Property(7).split(";")[0] + ";2052,1033"
  summary.Persist()
  base.Commit()
} catch (error) {
  WScript.StdErr.WriteLine(error.message)
  WScript.Quit(1)
}
