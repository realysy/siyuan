<p align="center">
<img alt="SiYuan" src="https://b3log.org/images/brand/siyuan-128.png">
<br>
<em>From thought to insight, with agents</em>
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
<b>English</b>
| <a href="README.md">中文</a>
| <a href="README.ja.md">日本語</a>
| <a href="README.tr.md">Türkçe</a>
| <a href="README.pt-BR.md">Português</a>
| <a href="README.vi.md">Tiếng Việt</a>
</p>

---

## 💡 Introduction

This is a modified version based on the official [SiYuan](https://github.com/siyuan-note/siyuan). The main changes are as follows:

### v3.9.1-alpha.12-watch-preview

A pull request was submitted upstream: [siyuan-note/siyuan#22118](https://github.com/siyuan-note/siyuan/pull/22118), but it was not accepted or merged by the official project.

- Automatically watch external `.sy` documents and notebooks in the workspace `data` directory and index changes incrementally in the background
- Refresh the document tree, editor, outline, and backlinks after external document additions, modifications, deletions, or notebook open/close changes
- Detect changes by file size and modification time, including same-size content edits, and reindex them
- Recognize kernel self-writes to avoid duplicate indexing, and retry failed indexing automatically
- Verify the notebook and path when a document is moved across notebooks to avoid deleting the index at the new location
- Watch `.siyuan/conf.json` and handle externally closed or reopened notebooks, including mounting, index cleanup, and frontend broadcasts
- Fix a potential fsnotify deadlock on Windows
- Enabled by default with no new configuration switch; rebuild the index once after the first upgrade
- Provide Windows/Linux file-replacement update packages and dev update/restore scripts (`scripts/dev-apply-update.sh`, `scripts/dev-restore-udpate.sh`)

## 🚀 Download Setup

Download the latest update packages from [Releases](https://github.com/realysy/siyuan/releases).

## 🙏 Acknowledgement

Thanks to [SiYuan](https://github.com/siyuan-note/siyuan) and its contributors for the original project.

## 📄 License

[AGPL-3.0](LICENSE)
