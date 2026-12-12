# GAsset

[English](README.md) · 简体中文

GAsset 是面向本地和远程工作区的游戏资产管理工具，使用 Go、MyGo 和 SQLite 构建。桌面应用与无界面 MCP 服务共用同一套工作区运行时。

- 在独立文件窗格中浏览、排序和筛选已挂载的文件夹，审核复制、移动和删除操作，并恢复支持撤销的改动。
- 预览资产，打开类图、脑图和效果图，再返回原来的文件位置。
- 在版本控制中浏览 Git 和 SVN 项目、查看改动，并对比文档和图片版本。
- 连接远程工作区，或通过 MCP 提供无界面的工作区服务。

## 快速开始

GAsset 发行版支持 Windows、macOS 和 Linux 的 x64 与 ARM64。请下载对应目标的宿主、运行库、资源和插件文件。Windows 的 EXE 和 macOS 的 `.app` 与配套目录放在一起，Linux 用 `install.sh` 安装下载目录中的文件。正式版和 `GAsset Dev` 可以同时安装。[版本下载](https://github.com/lcgamedevelop/GAsset/releases) · [构建目标](docs/current/documents/building.md#build-targets)

从源码构建 Windows x64 包需要 Node.js 26 和 [go.mod](go.mod) 指定的 Go 版本。在 macOS 或 Linux 上还需要 `unzip` 来解压随包交付的媒体解码器。在仓库根目录运行以下命令。

```sh
npm --prefix src/viewer ci
node src/build/package.mjs --target windows-amd64
```

打开 `build/go-port-packages/windows-amd64/GAsset.exe`，保留同目录的 `runtime/`、`assets/` 和 `plugins/`。Apple Silicon 使用 `--target darwin-arm64`，Intel Mac 使用 `--target darwin-amd64`。Linux 按架构选择对应的构建目标。[构建与运行](docs/current/documents/building.md)

## 文档

- [工作区和文件](docs/current/documents/filesystem.md) · [设置](docs/current/documents/settings.md) · [键盘快捷键](docs/current/documents/keyboard-shortcuts.md)
- [无界面与远程 MCP](docs/current/documents/mcp-host.md) · [插件与 SDK](docs/current/documents/plugin-boundaries.md)
- [架构](docs/current/documents/architecture.md) · [文档索引](docs/README.md)

## 贡献与许可

从 `dev` 创建短期分支，并向 `dev` 提交 PR。贡献指南和发布指南说明合并前检查、按需预览和从 `main` 发正式版的流程。[贡献指南](CONTRIBUTING.md) · [版本与发布](docs/current/documents/releasing.md) · [安全问题报告](SECURITY.md)

GAsset 使用 MIT 许可证。随包分发的第三方组件适用各自的许可证。[许可证](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES.md)
