# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> Cleans up removable『Genshin Impact』resources (~43GB with `CNRELWin7.0.0_R47805902_S47829085_D47985349`) without triggering a full integrity check

[![Genshin Impact 7.2 (PC): 48.1 GB freed](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

See it in action: [【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## Usage

Get it from [Releases](https://github.com/Sn0wo2/genshin-cleaner/releases) and run it — installs are detected automatically, and nothing is touched until you confirm. The CLI (`genshin-cleaner-backend`) is dry-run by default; pass `--delete` to apply, `--help` for all flags.

> [!TIP]
> The launcher may restore some files after an update. If that happens, run `genshin-cleaner` again.
