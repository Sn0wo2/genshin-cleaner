# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> Clean up removable resource files in the Genshin Impact installation directory (approximately 81.7 GB in `CNRELWin7.2.0_R49530578_S49684090_D49419538`)

[![Genshin Impact 7.2 (PC): Reclaim 48.1 GB](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[Genshin Impact v7.2: Reclaim 48.1 GB! Open-source cleanup tool: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

> [!TIP]
> If `YuanShen.exe / GenshinImpact.exe` triggers a resource integrity check, previously cleaned resources may need to be redownloaded. We will continue exploring compatibility solutions that do not interfere with the game process.  
> For now, you may consider using [Starward](https://github.com/Scighost/Starward)'s hot update takeover feature to reduce the need to redownload cleaned resources.
>
> Genshin Cleaner is designed to trade some redownload costs for disk space. It only makes sense to use it if you are comfortable with this trade-off.

### Before You Use

This tool directly deletes or truncates selected Genshin Impact resource files and cannot restore them. To recover these files, use the resource repair feature in the launcher or the game.

### Side Effects You Should Know About

- Removed cutscenes may result in a black screen or be skipped entirely.

> [!WARNING]
> **Think twice before removing "MusicGame audio" and "Audio packs (.pck)", as doing so will affect your gameplay experience!**

<table>
  <tr>
    <td><img alt="In-game voice-over management showing Chinese at 0 B after cleaning audio resource packs" src=".github/assets/voice.png" width="100%"></td>
    <td><img alt="Game directory properties after cleanup: 62.1 GB, 9179 files" src=".github/assets/file.png" width="100%"></td>
  </tr>
</table>

#### About SSD Wear

Even if a resource integrity check is triggered after every game update (every 42 days) and you need to redownload ~80 GB of resources, this amounts to only ~695 GB of additional resource writes per year.

Taking a 1 TB SSD as an example:

- QLC (100 TBW): ~0.70% of rated TBW per year
- TLC (600 TBW): ~0.12% of rated TBW per year

Compared to everyday game updates, software installations, system updates, and cache writes, this additional wear is generally negligible and not a major concern.

### Disclaimer

Genshin Cleaner is a third-party open-source tool and is not affiliated with miHoYo or HoYoverse.

**Genshin Cleaner does not interfere with the game process or modify game memory.**

To date, we have not observed any cases of account penalties resulting from the use of Genshin Cleaner.

As game mechanics may change with future updates, this tool makes no guarantees regarding compatibility or safety in future versions.

This tool is provided as is. Please review your selections before proceeding and use it voluntarily at your own risk.
