# Genshin Cleaner

[![CI](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/ci.yml) [![CodeQL](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/codeql.yml) [![Release](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml/badge.svg)](https://github.com/Sn0wo2/genshin-cleaner/actions/workflows/release.yml) [![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/Sn0wo2/genshin-cleaner)

[简体中文](README.md) | [English](README.en.md)

> 清理『原神』安装目录中的可移除资源文件(`CNRELWin7.2.0_R49530578_S49684090_D49419538` 下约 81.7GB), 或将它们移入资源库以释放磁盘空间

[![原神 7.2 (PC): 腾出 48.1 GB](.github/assets/preview.png)](https://www.bilibili.com/video/BV1F2krz3EMD)

[【原神 v7.2】腾出 48.1 GB！开源清理工具: Genshin Cleaner](https://www.bilibili.com/video/BV1F2krz3EMD) (bilibili)

## 使用须知

Genshin Cleaner 是第三方开源工具, 与米哈游及 HoYoverse 无关

> [!CAUTION]
> **本工具会直接删除或清零所选的「原神」资源文件, 且无法通过本工具恢复!**
>
> 如需恢复, 请使用启动器或游戏内的资源修复功能

## 清理后的影响

1. 相关过场动画可能黑屏或被直接跳过
2. 清理「MusicGame 音频」和「音频资源包」可能影响游戏体验
3. 游戏更新或资源完整性校验可能导致已清理的资源被重新下载

> [!WARNING]
> **请慎重清理影响游戏体验的「MusicGame 音频」和「音频资源包」!**
>
> _如果临近游戏版本更新, 建议在游戏版本更新及预下载资源合并完成后再进行清理, 否则你可能会重新下载一大堆资源..._

<table>
  <tr>
    <td><img alt="清理音频资源包后, 游戏内语音包管理显示汉语 0B" src=".github/assets/voice.png" width="100%"></td>
    <td><img alt="清理后游戏目录属性: 62.1 GB, 9179 个文件" src=".github/assets/file.png" width="100%"></td>
  </tr>
</table>

> [!TIP]
> 建议搭配 [Starward](https://github.com/Scighost/Starward) 的热更新接管功能, 减少已清理资源被重新下载的情况

> [!IMPORTANT]
> 若游戏本体 (`YuanShen.exe` / `GenshinImpact.exe`) 触发资源完整性校验, 仍可能需要重新下载已清理的资源
>
> 目前暂无可靠的解决方案, 作者将继续研究无需修改游戏进程的兼容方案

### 关于 SSD 磨损

即使每 42 天游戏更新触发一次资源完整性校验, 需要重新下载 ~80 GB 资源, 每年也仅增加 ~695 GB 写入量

以 1 TB SSD 为例:

- QLC (100 TBW): 每年约 0.70%
- TLC (600 TBW): 每年约 0.12%

相比日常的游戏更新、软件安装、系统更新及缓存写入, 这点额外写入量通常微不足道

## 免责声明

截至目前, 开发者尚未观察到因使用本工具而导致的账号处罚案例

由于游戏机制可能随版本更新而变化, 本工具不保证未来版本的兼容性及安全性

本工具按现状提供, 请在确认所选内容后自愿使用, 并自行承担操作产生的后果

---

_我们暂时不考虑任何侵入游戏进程的方案_

_遇到奇奇怪怪的小 Bug 或者 Feature Request 欢迎到 [Issues](https://github.com/Sn0wo2/genshin-cleaner/issues) 反馈~_

_你的 Star 是开源项目作者继续维护的动力_

<a href="https://www.star-history.com/?repos=sn0wo2%2Fgenshin-cleaner&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=sn0wo2/genshin-cleaner&type=date&legend=top-left" />
 </picture>
</a>