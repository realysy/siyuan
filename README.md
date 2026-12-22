<p align="center">
<img alt="SiYuan" src="https://b3log.org/images/brand/siyuan-128.png">
<br>
<em>从思考到洞见，与智能体同行</em>
<br><br>
<a title="Build Status" target="_blank" href="https://github.com/siyuan-note/siyuan/actions/workflows/cd.yml"><img src="https://img.shields.io/github/actions/workflow/status/siyuan-note/siyuan/cd.yml?style=flat-square"></a>
<a title="Releases" target="_blank" href="https://github.com/siyuan-note/siyuan/releases"><img src="https://img.shields.io/github/release/siyuan-note/siyuan.svg?style=flat-square&color=9CF"></a>
<a title="Downloads" target="_blank" href="https://github.com/siyuan-note/siyuan/releases"><img src="https://img.shields.io/github/downloads/siyuan-note/siyuan/total.svg?style=flat-square&color=blueviolet"></a>
<br>
<a title="Docker Pulls" target="_blank" href="https://hub.docker.com/r/b3log/siyuan"><img src="https://img.shields.io/docker/pulls/b3log/siyuan.svg?style=flat-square&color=green"></a>
<a title="Docker Image Size" target="_blank" href="https://hub.docker.com/r/b3log/siyuan"><img src="https://img.shields.io/docker/image-size/b3log/siyuan.svg?style=flat-square&color=ff96b4"></a>
<a title="Hits" target="_blank" href="https://github.com/siyuan-note/siyuan"><img src="https://hits.b3log.org/siyuan-note/siyuan.svg"></a>
<br>
<a title="AGPLv3" target="_blank" href="https://www.gnu.org/licenses/agpl-3.0.txt"><img src="https://img.shields.io/badge/license-AGPLv3-orange.svg?style=flat-square"></a>
<a title="Code Size" target="_blank" href="https://github.com/siyuan-note/siyuan"><img src="https://img.shields.io/github/languages/code-size/siyuan-note/siyuan.svg?style=flat-square&color=yellow"></a>
<a title="GitHub Pull Requests" target="_blank" href="https://github.com/siyuan-note/siyuan/pulls"><img src="https://img.shields.io/github/issues-pr-closed/siyuan-note/siyuan.svg?style=flat-square&color=FF9966"></a>
<br>
<a title="GitHub Commits" target="_blank" href="https://github.com/siyuan-note/siyuan/commits/master"><img src="https://img.shields.io/github/commit-activity/m/siyuan-note/siyuan.svg?style=flat-square"></a>
<a title="Last Commit" target="_blank" href="https://github.com/siyuan-note/siyuan/commits/master"><img src="https://img.shields.io/github/last-commit/siyuan-note/siyuan.svg?style=flat-square&color=FF9900"></a>
<br><br>
<a title="X" target="_blank" href="https://x.com/siyuan_note"><img alt="X Follow" src="https://img.shields.io/badge/%40siyuan__note-000000?logo=x&style=flat-square"></a>
<a title="YouTube" target="_blank" href="https://www.youtube.com/channel/UCAWYVSVjuRFdebBjAUrfnkw"><img alt="SiYuan YouTube" src="https://img.shields.io/badge/YouTube-FF0000?logo=youtube&logoColor=white&style=flat-square"></a>
<br><br>
<a href="https://trendshift.io/repositories/3949" target="_blank"><img src="https://trendshift.io/api/badge/repositories/3949" alt="siyuan-note%2Fsiyuan | Trendshift" style="width: 250px; height: 55px;" width="250" height="55"/></a>
</p>

<p align="center">
<b>中文</b>
| <a href="README.en.md">English</a>
| <a href="README.ja.md">日本語</a>
| <a href="README.tr.md">Türkçe</a>
| <a href="README.pt-BR.md">Português</a>
| <a href="README.vi.md">Tiếng Việt</a>
</p>

---

## 💡 简介

这是基于思源笔记官方（[siyuan-note/siyuan](https://github.com/siyuan-note/siyuan)）的修改版，主要修改内容如下：

### v3.9.1-alpha.12-watch-preview

本版本已向上游提交 PR：[siyuan-note/siyuan#22118](https://github.com/siyuan-note/siyuan/pull/22118)，但官方未接受合并。

- 自动监听工作空间 `data` 目录中的外部 `.sy` 文档和笔记本变更，并在后台增量索引
- 外部新增、修改、删除文档或笔记本开关后自动刷新文档树、编辑器、大纲和反链
- 按文件大小和修改时间检测文档变化，包括同字节长度的内容修改，并重新索引
- 识别内核自身写入，避免重复索引；索引失败自动重试
- 跨笔记本移动文档时按笔记本和路径校验，避免误删目标位置索引
- 监听 `.siyuan/conf.json`，处理外部关闭或重新打开笔记本时的挂载、索引清理和前端广播
- 修复 Windows 上文件事件监听可能死锁的问题
- 未新增配置开关，升级后默认启用；首次升级后需要手动重建一次索引
- 提供 Windows/Linux 文件替换更新包和开发用更新、恢复脚本（`scripts/dev-apply-update.sh`、`scripts/dev-restore-udpate.sh`）

### 笔记仓库同步注意

监听器会在工作空间 `conf/data-watch.json` 保存文档大小和修改时间快照，用于跨启动比较外部变更。该文件属于设备本地运行时状态，不同设备的文件修改时间不同，不应提交到 Git 或在多设备间同步。使用 Git 管理笔记仓库时，请将 `/conf/data-watch.json` 加入 `.gitignore`。删除该文件后内核会在下次启动时重新建立快照，不影响笔记内容。

## 🚀 下载安装

请从 [Releases](https://github.com/realysy/siyuan/releases) 下载最新更新包。

## 🙏 鸣谢

感谢 [思源笔记](https://github.com/siyuan-note/siyuan) 及其贡献者。

## 📄 许可

[AGPL-3.0](LICENSE)
