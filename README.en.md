# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> Cleans up removable resource files in the『Genshin Impact』installation directory (~81.7GB under `CNRELWin7.2.0_R49530578_S49684090_D49419538`)

[![Genshin Impact 7.2 (PC): 48.1 GB freed](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## Usage

If you are not sure which file to download from the [Release](https://github.com/Sn0wo2/genshin-cleaner/releases) page, get `genshin-cleaner-x.x.x-x64.msi` (nobody uses x86 anymore, right?)

| File | Notes |
| --- | --- |
| `genshin-cleaner-x.x.x-x64.msi` / `-x86.msi` | Installer (default): all runtimes bundled, works out of the box |
| `genshin-cleaner-x.x.x-portable-x64.zip` / `-x86.zip` | Portable (default): extract and run, all runtimes bundled |
| `genshin-cleaner-x.x.x-lite-x64.msi` / `-lite-x86.msi` | Installer (small): runtimes not bundled — install the [.NET Desktop Runtime 7.0 or newer](https://dotnet.microsoft.com/download/dotnet/7.0/runtime) and the [Windows App SDK Runtime](https://learn.microsoft.com/windows/apps/windows-app-sdk/downloads) first (x64/x86) |
| `genshin-cleaner-x.x.x-portable-lite-x64.zip` / `-portable-lite-x86.zip` | Portable (small): extract and run; same runtime requirements as the lite installer |
| `genshin-cleaner-x.x.x_windows_amd64.zip` / `_386.zip` | CLI backend only, `genshin-cleaner-backend` |

> [!TIP]
> The launcher may restore some files after an update. If that happens, run `genshin-cleaner` again.

### Usage notes

Genshin Cleaner is a third-party open-source tool and is not affiliated with miHoYo or HoYoverse.

This tool deletes or truncates the selected『Genshin Impact』resource files and cannot restore them. To recover them, use the launcher's or the game's built-in resource repair feature.

### Consequences of cleaning

- Cleaned cutscenes may show a black screen or get skipped
- If you clean **MusicGame or audio packs**, **the deleted in-game music / audio will no longer play!!!**

  <table>
    <tr>
      <td><img alt="After cleaning audio packs, the in-game voice pack manager shows Chinese at 0B" src=".github/assets/voice.png" width="100%"></td>
      <td><img alt="Game folder properties after cleaning: 62.1 GB, 9179 files" src=".github/assets/file.png" width="100%"></td>
    </tr>
  </table>
- Consider pairing with [Starward](https://github.com/Starward-Launcher/Starward) and its hot-update takeover to reduce cleaned resources being re-downloaded
- If the game itself (YuanShen.exe / GenshinImpact.exe) triggers the resource integrity check, the cleaned resources may need to be re-downloaded. There is no reliable solution yet; the author will keep researching a compatible one that does not modify the game process

### Disclaimer

To date, the developer has not observed any account penalty caused by using this tool.

As game mechanics may change with updates, this tool does not guarantee compatibility or safety in future versions.

This tool is provided as-is; please review your selection, use it voluntarily and take responsibility for the consequences.

---

Your Star keeps this open-source project going: [GitHub](https://github.com/Sn0wo2/genshin-cleaner)
