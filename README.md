# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> 清理『原神』安装目录中的可移除资源文件(`CNRELWin7.2.0_R49530578_S49684090_D49419538` 下约 81.7GB)

[![原神 7.2 (PC)：腾出 48.1 GB](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## 使用

如果你不确定你应该去 [Release](https://github.com/Sn0wo2/genshin-cleaner/releases) 下载哪个的话, 就下载`genshin-cleaner-x.x.x-x64.msi`(应该没有人会用x86了吧)

| 文件 | 说明 |
| --- | --- |
| `genshin-cleaner-x.x.x-x64.msi` / `-x86.msi` | 安装版（默认）, 内置全部运行时 |
| `genshin-cleaner-x.x.x-portable-x64.zip` / `-x86.zip` | 便携版（默认）, 内置全部运行时 |
| `genshin-cleaner-x.x.x-lite-x64.msi` / `-lite-x86.msi` | 安装版（体积小）, 不内置运行时, 需先装 [.NET Desktop Runtime 7.0 或更新](https://dotnet.microsoft.com/download/dotnet/7.0/runtime) 与 [Windows App SDK Runtime](https://learn.microsoft.com/windows/apps/windows-app-sdk/downloads)（x64/x86） |
| `genshin-cleaner-x.x.x-portable-lite-x64.zip` / `-portable-lite-x86.zip` | 便携版（体积小）, 运行时要求同 lite 安装版 |
| `genshin-cleaner-x.x.x_windows_amd64.zip` / `_386.zip` | 仅 CLI 后端 `genshin-cleaner-backend` |

> [!TIP]
> 启动器可能在更新后恢复部分文件，遇到这种情况再运行一次 `genshin-cleaner` 即可。

### 使用须知

Genshin Cleaner 是第三方开源工具, 与米哈游、HoyoVerse 无关。

本工具会直接删除或清零所选的『原神』资源文件, 且无法通过本工具恢复。如需恢复, 请使用启动器或游戏内的资源修复功能。

### 清理后的影响

- 删除的过场动画可能黑屏或被直接跳过
- 如果你清理了 **MusicGame 或音频资源包**, **游戏内删除的音乐 / 音频将无法播放!!!**

  <table>
    <tr>
      <td><img alt="清理音频资源包后, 游戏内语音包管理显示汉语 0B" src=".github/assets/voice.png" width="100%"></td>
      <td><img alt="清理后游戏目录属性: 62.1 GB, 9179 个文件" src=".github/assets/file.png" width="100%"></td>
    </tr>
  </table>

- 建议搭配 [Starward](https://github.com/Starward-Launcher/Starward) 的热更新接管功能, 减少已清理资源被重新下载的情况
- 若游戏本体 (YuanShen.exe / GenshinImpact.exe) 触发资源完整性校验, 可能需要重新下载已清理的资源。目前暂无可靠的解决方案, 作者将继续研究无需修改游戏进程的兼容方案

### 免责声明

截至目前, 开发者尚未观察到因使用本工具而导致的账号处罚案例。

由于游戏机制可能随版本更新而变化, 本工具不保证未来版本的兼容性及安全性。

本工具按现状提供, 请在确认所选内容后自愿使用, 并自行承担操作产生的后果。

---

你的 Star 是开源项目作者继续维护的动力: [GitHub](https://github.com/Sn0wo2/genshin-cleaner)
