"""Make a self-contained distribution from a pinned official snapshot."""
from __future__ import annotations
import argparse
from datetime import datetime, timezone
from hashlib import file_digest
import json
from pathlib import Path
import re
import shutil
import subprocess
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED, ZIP_STORED


def check(ok, label):
    if not ok:
        raise ValueError(label)


def checksum(path):
    with path.open("rb") as f:
        return file_digest(f, "sha256").hexdigest()


def catalog_name(diff):
    check(type(diff) is int and 0 <= diff <= 100000, "invalid diff number")
    return f"p_{diff}_m.ss_win.mani" if diff else "ss_win.mani"


def check_baseline(official, plan, *, maintenance=True):
    # Historical observations predate recording game/client in the snapshot.
    name = catalog_name(plan["diff_no"])
    check(type(maintenance) is bool and official["maintenance"] is maintenance and official["region"] == plan["region"] and
          (maintenance or ("game_version" in official and "client" in official)) and
          official.get("game_version", "2.3.0") == plan["game_version"] and
          official.get("client", "2.0.0") == plan["client"] and
          type(official["revision"]) is int and 0 < official["revision"] == plan["revision"] and
          type(official["diff"]) is int and official["diff"] == plan["diff_no"] and
          official["res_ver"] == plan["res_ver"] and
          official["sha256"].get(name) == plan["catalog_sha256"], "baseline changed")


def crlf(s):
    return (s.replace("\r\n", "\n").strip()+"\n").replace("\n", "\r\n").encode("utf8")


def instructions(plan, exe):
    jp = plan["region"] == "JP"
    label = "日服简体中文汉化" if jp else "国服反和谐"
    marker = "StellaSora.exe" if jp else "xtlr.exe"
    required = "系统盘约 3 GB、游戏盘约 2 GB" if jp else "系统盘约 7 GB、游戏盘约 4 GB"
    scope = """本包沿用日服的账号区服、画面与日语配音，替换简体中文文案、剧情、
字幕、字体、界面文字和加载漫画。角色插画与文字混在一起时，只处理
核对过的文字区域。少数旧称号、服装和招募图保留日文，网页公告、
部分合规提示和第三方页面仍按日服显示。""" if jp else """本包沿用国服的账号区服、文案和配音，处理静态秘纹、角色与 NPC 立绘、
剧情立绘、卡池封面、图标及界面、Live2D 动态模型。涉及图文混排时
保留国服文字。不会改变角色属性、招募概率或奖励内容。"""
    return crlf(fr"""星塔旅人  |  {label}  |  {plan["game_version"]} 自适应版

适用于 Windows 10 / 11 x64，需安装对应区服的 PC 客户端。
制包基线为修订 {plan["revision"]}、差分 {plan["diff_no"]}、资源 {plan["res_ver"]}，共 {len(plan["files"])} 个目标文件。
这是制作时的版本记录。正常更新后，资源号和实际写入数量可能发生变化。

可以提前下载并完整解压。请等游戏内的最后一次更新和校验完成后再安装。

一、安装

1. 以前打过补丁的玩家，请在官方更新前，先用旧补丁或原工具箱还原。
   如果已经带着旧补丁更新，请先通过官方渠道修复游戏，重新完成游戏内
   资源校验。请勿把旧版本的备份覆盖到更新后的游戏。

2. 用官方启动器正常启动游戏，完成最后一批资源下载和校验，再完全退出
   游戏及启动器。关闭其他补丁工具。确认已完成更新后再进行下一步。

3. 将整个压缩包解压到游戏目录以外的普通文件夹。不要直接从压缩包里
   运行，也不要把 resources.pack 或 runtime.pack 复制到游戏目录。
   预留{required}的空间。同一盘请合并计算。
   本包自带运行环境，无需安装 Python。

4. 双击「{exe}」。按回车选择游戏目录里的 {marker}，
   也可直接粘贴游戏目录路径。选择主程序文件只用于定位，不会启动游戏。
   输入 1 安装。看到“安装完成”后再用平时的方式进入游戏。

二、预检、验证与还原

选择 2 可以只做预检，检查包是否完整、游戏资源是否匹配，并在临时目录
试生成文件。预检通过只说明当前资源可处理，安装时还会重新核对版本。
维护期仍是预下载基线时，安装会暂停。末包下发后或正式开服时，
请在游戏内完成所有更新，退出游戏后重新选择 1。

选择 3 可离线检查已安装的文件和备份。重复安装同一版本会先核验，
不会把补丁文件当作原件再备份。

下次官方更新前，打开同一个工具，选择原游戏目录，输入 4 并确认还原。
还原后再正常更新。备份保存在当前 Windows 账号的
%LOCALAPPDATA%\StellaSoraCafe\Adaptive 文件夹。还原前不要删除备份、
移动游戏目录或更换 Windows 账号。验证与还原不依赖补丁下载服务。

三、兼容范围

{scope}

安装和预检只向对应区服的官方资源服务查询版本及校验信息，补丁内容
已随本包提供。工具只处理核对过的资源文件，不改游戏程序、版本号或
官方资源清单。它不会替你下载官方更新，也不会在后台启动游戏。

遇到同版本的小幅变更，工具会保留无关的官方内容，在本地生成适配文件。
如果目标内容、资源结构或版本已超出可核对范围，工具会停止。此时请
保留提示信息，勿手动覆盖游戏文件。较大的后续更新可能需要新版补丁。

四、常见问题

• 提示版本不一致或仍在维护时，确认区服正确，并等官方更新完成。
• 无法联系官方资源服务时，请检查网络，稍后重新运行，无需重下补丁。
• 提示缺少原件或有外部修改时，请还原旧补丁，必要时用官方修复。
• 如果写入时意外退出，请保持游戏关闭，再用同一工具选择 3 检查。
  若提示还原失败或资源已改变，请勿强行覆盖，先保留备份和提示信息。
• 不要与其他修改相同资源的工具同时使用。安装后若又收到官方更新，
  请先还原，再完成游戏内更新，之后可用本包重新预检。

本工具为非官方社区项目。使用前请了解游戏服务规则和资源修改风险。
""")


def info(name, compression):
    i = ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
    i.create_system = 3
    i.external_attr = 0o100644 << 16
    i.compress_type = compression
    i._compresslevel = 5 if compression else None
    return i


def notices(runtime):
    root = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    sysroot = Path(subprocess.check_output(["go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/sys"], text=True).strip())
    repo = Path(__file__).resolve().parents[2]
    text = ["构建组件与许可", "补丁程序 / NoyaBox", (repo/"LICENSE").read_text("utf8"),
            "Go", (root/"LICENSE").read_text("utf8"), "golang.org/x/sys", (sysroot/"LICENSE").read_text("utf8")]
    with ZipFile(runtime) as z:
        text.extend(["CPython 环境及组件版本", z.read("versions.json").decode(), "CPython", z.read("LICENSE.txt").decode()])
        for name in sorted(z.namelist()):
            if ".dist-info/" in name and Path(name).name.lower().startswith(("license","copying","notice")):
                text.extend([name, z.read(name).decode("utf8", errors="replace")])
    text.append("Microsoft Visual C++ Redistributable x64. Microsoft Corporation.")
    return crlf("\n\n".join(text))


def seal(build, evidence, destination, tag, *, maintenance=True):
    folder = build/tag
    exe = "日服汉化.exe" if tag == "JP" else "国服反和谐.exe"
    paths = [folder/exe, folder/"resources.pack", folder/"runtime.pack"]
    with ZipFile(paths[1]) as pack:
        plan = json.loads(pack.read("plan.json"))
        check(len(pack.namelist()) == len(plan["files"])+1, "payload count")
    game = plan["game_version"]
    check(re.fullmatch(r"\d+\.\d+\.\d+", game) and tag == plan["region"], "region or game version")
    official = json.loads((evidence/tag/"observation.json").read_bytes())
    check_baseline(official, plan, maintenance=maintenance)
    version = "JP_ZH" if tag == "JP" else "CN_Art"
    stem = f"StellaSora_{version}_v{game}_Adaptive"
    destination.mkdir(parents=True, exist_ok=True)
    out = destination/(stem+".zip")
    temp = destination/(stem+".pending")
    hashes = {p.name:checksum(p) for p in paths}
    binary = paths[0].read_bytes()
    for p in paths[1:]:
        check(hashes[p.name].encode() in binary, "executable pins a different "+p.name)
    check(not any(p.exists() for p in [out,temp,out.with_suffix(".zip.sha256"),out.with_suffix(".sealed.json")]),
          "never overwrite a frozen build")
    notes = instructions(plan, exe)
    check(b"\n" not in notes.replace(b"\r\n", b"") and not notes.startswith(b"\xef\xbb\xbf"), "text encoding")
    started = datetime.now(timezone.utc).isoformat()
    with ZipFile(temp, "x") as outer:
        outer.writestr(info(stem+"/使用说明.txt", ZIP_DEFLATED), notes)
        outer.writestr(info(stem+"/组件许可.txt", ZIP_DEFLATED), notices(paths[2]))
        for src in paths:
            record = info(stem+"/"+src.name, ZIP_STORED if src.name=="runtime.pack" else ZIP_DEFLATED)
            record.file_size = src.stat().st_size
            with src.open("rb") as f, outer.open(record, "w") as w:
                shutil.copyfileobj(f, w, 2**20)
    with ZipFile(temp) as checkzip:
        check(len(checkzip.namelist()) == 5, "extra entries")
        for src in paths:
            with checkzip.open(stem+"/"+src.name) as f:
                check(file_digest(f, "sha256").hexdigest() == hashes[src.name], "readback: "+src.name)
        check(checkzip.read(stem+"/使用说明.txt") == notes, "guide changed")
        check(checkzip.read(stem+"/组件许可.txt"), "missing license")
    h = checksum(temp)
    manifest = dict(region=tag, game=game, sha256=h, name=out.name, bytes=temp.stat().st_size,
                    started_utc=started, frozen_utc=datetime.now(timezone.utc).isoformat(),
                    baseline=official, files=hashes, targets=len(plan["files"]))
    temp.rename(out)
    out.with_suffix(".zip.sha256").write_bytes(crlf(h+"  "+out.name))
    out.with_suffix(".sealed.json").write_text(json.dumps(manifest,ensure_ascii=False,indent=2),encoding="utf8")
    print(out, manifest["bytes"], h, manifest["frozen_utc"], flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("region", choices=["JP","CN"])
    for k in ("build","snapshot","output"):
        parser.add_argument(k, type=Path)
    args = parser.parse_args()
    seal(args.build, args.snapshot, args.output, args.region)
