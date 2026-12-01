# StellaSoraTracker 引擎

引擎源自 [beichen24a1/StellaSoraTracker](https://github.com/beichen24a1/StellaSoraTracker)，由 StellaSoraTracker contributors 版权所有，按 [MIT License](LICENSE) 分发。

同步脚本按 Git 提交逐字节导入 `stellasora_toolkit/`、`LICENSE`、`pyproject.toml` 和 `docs/electron-protocol.json`，并跳过 Python 字节码缓存。`frontend/`、`resources.zip`、应用图标以及独立更新器的入口和打包配置均排除。`engine_entry.py` 调用 `stellasora_toolkit.desktop_engine.main()`。`upstream.json` 记录提交、同步时间、所需 RPC、逐文件 SHA-256，以及各类肖像的数量和优化前后的总字节数。

离线肖像保留上游的 `assets/travelers/<id>.png`、`assets/discs/<id>.png` 和 `assets/emblems/<id>.png`。同步使用 Pillow 将图像按比例缩至最长边 160 像素，保留透明通道。优化后的 PNG 超过 25 KiB 时，会尝试使用 256 色透明调色板进一步压缩。

## 同步

在仓库根目录用 PowerShell 执行。同步需要 Git 和已安装 Pillow 的 `.venv-tracker`。构建脚本会创建此环境，也可以单独初始化。

```powershell
py -3 -m venv .venv-tracker
.\.venv-tracker\Scripts\python.exe -m pip install 'Pillow>=10'
```

```powershell
.\scripts\sync-tracker-upstream.ps1
.\scripts\sync-tracker-upstream.ps1 -LocalSource 'C:\Users\HePudding\AppData\Local\Temp\stella-sora-tracker-audit' -Commit 041dd39270b3a312301ea51aef25e955f128aaa3
.\scripts\sync-tracker-upstream.ps1 -CheckOnly
```

第一条命令同步上游 `main`，第二条从本地 Git 仓库读取指定的提交。使用 `-Ref` 可以选择分支，`-Commit` 优先于 `-Ref`，接受提交或标签。`-CheckOnly` 使用 Git 和 Python 3 检查现有文件的 SHA-256、RPC 契约、肖像数量和总大小。附加来源参数时，也比对指定提交的源码和肖像文件名。若 Git 检出时转换了换行符，使用 `-Commit` 指定清单中的提交重新同步，即可恢复原始字节。

## 构建与运行

```powershell
.\scripts\build-tracker-engine.ps1
```

脚本使用稳定版 CPython 3.10–3.14，通过 `py -0p` 和 PATH 搜索可用版本。对不在搜索范围内的安装，使用 `-PythonExe 'C:\path\to\python.exe'`。脚本安装 Pillow 和 PyInstaller 的 wheel，复用 `.venv-tracker`，并在离线 JSON Lines 冒烟测试通过后发布 `build\engine\StellaSoraEngine.exe`。`-OneFile:$false` 会生成 `build\engine\StellaSoraEngine\`，部署时保留整个目录。上游 `build_electron.ps1` 使用控制台模式和目录打包，排除 `PySide6`、`PyQt6`、`tkinter`，引擎没有隐藏导入或额外子模块收集参数。

构建同时生成 `build\engine\assets\`。分发时把引擎和 `assets\` 一并放在 `ss-cafe-tool.exe` 同目录，或一并放在其 `engine\` 子目录。Go 启动器会自动传入 `--assets`，也可用 `SS_CAFE_TRACKER_ASSETS` 指定肖像目录。在 PowerShell 中可直接运行源码进行离线开发。

```powershell
.\.venv-tracker\Scripts\python.exe -B .\third_party\stellasora-tracker\engine_entry.py --offline --output .\build\engine-dev-data --app-root .\build
```

Go 前端使用项目自己的数据目录，保持 `auto_upload_hhmx` 和 `auto_upload_hhmx_progress` 关闭，并仅调用清单中的 RPC。当前上游会读取已有目录中的上传偏好，复用其他客户端的数据目录前需检查这两个值。
