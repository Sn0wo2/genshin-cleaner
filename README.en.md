# Genshin Cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> Clean up removable resource files in the Genshin Impact installation directory (approximately 81.7 GB in `CNRELWin7.2.0_R49530578_S49684090_D49419538`), or move them into a resource library to free up disk space

[![Genshin Impact 7.2 (PC): Reclaim 48.1 GB](.github/assets/preview-en.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[Genshin Impact v7.2: Reclaim 48.1 GB! Open-source cleanup tool: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## Before You Begin

Genshin Cleaner is a third-party open-source tool and is not affiliated with miHoYo or HoYoverse

> [!CAUTION]
> **This tool directly deletes or zeroes out selected Genshin Impact resource files, and cannot restore them!**
>
> To restore these files, please use the resource repair feature in the launcher or the game itself

## Effects of Cleanup

1. Affected cutscenes may display a black screen or be skipped entirely
2. Removing "MusicGame audio" and "Audio packs" may affect your gameplay experience
3. Game updates or resource integrity checks may cause removed resources to be downloaded again

> [!WARNING]
> **Think twice before removing "MusicGame audio" and "Audio packs", as doing so may affect your gameplay experience!**
>
> _If a game update is approaching, I recommend waiting until the update and pre-downloaded resource merging are complete before running the cleanup. Otherwise, you might end up downloading a bunch of resources again..._

<table>
  <tr>
    <td><img alt="In-game voice-over management showing Chinese at 0 B after cleaning audio resource packs" src=".github/assets/voice.png" width="100%"></td>
    <td><img alt="Game directory properties after cleanup: 62.1 GB, 9179 files" src=".github/assets/file.png" width="100%"></td>
  </tr>
</table>

> [!TIP]
> We recommend using [Starward](https://github.com/Scighost/Starward) with its hot update takeover feature to reduce the likelihood of removed resources being downloaded again

> [!IMPORTANT]
> If the game itself (`YuanShen.exe` / `GenshinImpact.exe`) triggers a resource integrity check, you may still need to download the removed resources again
>
> There is currently no reliable solution. The developer will continue exploring compatible approaches that do not involve modifying the running game process

### About SSD wear

Even if a resource integrity check is triggered after every game update (every 42 days) and you need to redownload ~80 GB of resources, this amounts to only ~695 GB of additional writes per year.

Taking a 1 TB SSD as an example:

- QLC (100 TBW): ~0.70% per year
- TLC (600 TBW): ~0.12% per year

Compared to everyday game updates, software installations, system updates, and cache writes, this additional wear is generally negligible.

## Disclaimer

To date, the developer has not observed any cases of account penalties resulting from the use of this tool

As game mechanisms may change with future updates, this tool does not guarantee compatibility or safety in future versions

This tool is provided as is. Please review your selections carefully, use it at your own discretion, and take responsibility for the consequences of your actions

---

_For now, we are not considering any approaches that involve tampering with the running game process_

_If you run into any weird little bugs or have any feature requests, feel free to open an issue on [GitHub](https://github.com/Sn0wo2/genshin-cleaner/issues)~_

_Your Star motivates the developer to keep maintaining this open-source project_

<a href="https://www.star-history.com/?repos=sn0wo2%2Fgenshin-cleaner&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&legend=top-left" />
 </picture>
</a>