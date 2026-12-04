# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> 清理『原神』中可移除的资源（`CNRELWin7.0.0_R47805902_S47829085_D47985349` 下约 43GB），不触发完整性校验

[![原神 7.2 (PC)：腾出 48.1 GB](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

实际效果演示：[【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## 使用

从 [Releases](https://github.com/Sn0wo2/genshin-cleaner/releases) 下载并运行 — 自动检测已安装的游戏，在你确认之前不会动任何文件。CLI（`genshin-cleaner-backend`）默认只做 dry run，加 `--delete` 才会实际执行，其余参数看 `--help`。

> [!TIP]
> 启动器可能在更新后恢复部分文件，遇到这种情况再运行一次 `genshin-cleaner` 即可。
