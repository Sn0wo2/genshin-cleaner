# genshin-cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> 清理『原神』安装目录中的可移除资源文件(`CNRELWin7.2.0_R49530578_S49684090_D49419538` 下约 81.7GB)

[![原神 7.2 (PC)：腾出 48.1 GB](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

> [!TIP]
> 若`YuanShen.exe / GenshinImpact.exe` 触发资源完整性校验, 可能需要重新下载已清理的资源。我们将继续研究无需侵入游戏进程的兼容方案  
> 目前, 你可以考虑搭配 [Starward](https://github.com/Scighost/Starward) 的热更新接管功能, 减少已清理资源被重新下载的情况
> 
> Genshin Cleaner 的定位就是用一定的重新下载成本换取磁盘空间, 接受这个取舍才有使用它的必要

### 使用须知

本工具会直接删除或清零所选的『原神』资源文件, 且无法通过本工具恢复。如需恢复, 请使用启动器或游戏内的资源修复功能

### 你需要知道的一些副作用

- 删除的过场动画可能黑屏或被直接跳过

> [!WARNING]
> **请慎重清理影响游戏体验的「MusicGame 音频」和「音频资源包」!**

  <table>
    <tr>
      <td><img alt="清理音频资源包后, 游戏内语音包管理显示汉语 0B" src=".github/assets/voice.png" width="100%"></td>
      <td><img alt="清理后游戏目录属性: 62.1 GB, 9179 个文件" src=".github/assets/file.png" width="100%"></td>
    </tr>
  </table>

#### 关于 SSD 磨损

即使每 42 天游戏更新, 触发了资源完整性校验, 你需要重新下载 ~80 GB 资源, 每年也仅增加 ~695 GB 的写入量

以 1 TB SSD 为例:

- QLC (100 TBW): 每年约 0.70%
- TLC (600 TBW): 每年约 0.12%

相比日常的游戏更新、软件安装、系统更新及缓存写入, 这点额外写入量通常微不足道, 无需过度担心

### 免责声明

Genshin Cleaner 是第三方开源工具, 与米哈游、HoYoverse 无关。

**Genshin Cleaner 不会侵入游戏进程, 也不会修改游戏内存**

截至目前, 我们未观察到因使用 Genshin Cleaner 而导致的账号处罚案例

由于游戏机制可能随版本更新而变化, 本工具不保证未来版本的兼容性及安全性

本工具按现状提供, 请在确认所选内容后自愿使用, 并自行承担操作产生的后果。
