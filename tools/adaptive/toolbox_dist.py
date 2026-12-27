"""Build offline bundles and stage each origin locally. Never publish."""
import hashlib
import json
from pathlib import Path
import zipfile

root = Path(__file__).resolve().parents[2] / "build/adaptive-230"
out = root / "toolbox"
exe = out / "noyabox.exe"

def digest(stream):
    return hashlib.file_digest(stream, "sha256").hexdigest()

def seal(path):
    with path.open("rb") as f:
        value = digest(f)
    path.with_suffix(path.suffix+".sha256").write_text(f"{value}  {path.name}\n", encoding="ascii")
    print(path.name, value, flush=True)
    return value

def build(tag, title, exe_hash):
    info = json.loads(next((root/"frozen").glob(f"*_{tag}_*.sealed.json")).read_bytes())
    src = root/"frozen"/info["name"]
    with src.open("rb") as stream:
        if digest(stream) != info["sha256"]:
            raise ValueError(src)
    stage = out/"cloud"/tag/"packages"
    stage.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(src) as z:
        for name in ("resources.pack", "runtime.pack"):
            h = info["files"][name]
            hashes = json.loads((root.parents[1]/"jploc/adaptive_parts.json").read_bytes())[h]
            with z.open(src.stem+"/"+name) as inp:
                for i, expected in enumerate(hashes):
                    data = inp.read(8*1024*1024)
                    if hashlib.sha256(data).hexdigest()!=expected:
                        raise ValueError(name)
                    (stage/f"{h}.part{i}").write_bytes(data)
                if inp.read(1):
                    raise ValueError("trailing data")
    text = f"""尘沙工具箱 · {title} 2.3.0
完整解压外层压缩包到游戏目录外的可写文件夹，保留里面的 ZIP 原名，无需二次解压。
已经使用工具箱的玩家请先退出旧版，把新版 {exe.name} 和 ZIP 放到原工具箱目录，保留原备份文件夹。
打开 {exe.name}，进入{title}。如已有旧补丁，请先用原安装工具还原。
维护期间可在「更多维护」预载。也可从「导入离线包」选择内层 ZIP。
在游戏内完成最后一次更新与校验，彻底退出游戏。回到工具箱刷新状态，勾选模块，点击「安装自适应补丁」。
安装时需要联网核对官方资源版本。若提示版本或原件不符，请停止安装并保留错误信息。
还原请使用同一工具箱页面的还原功能。请保留工具箱、缓存和备份。请勿叠加运行 ZIP 中的独立安装程序。
"""
    dest = out/f"NoyaBox_{tag}_2.3.0.zip"
    with zipfile.ZipFile(dest, "w") as z:
        z.write(exe, exe.name, compress_type=zipfile.ZIP_DEFLATED)
        z.write(src, src.name)
        z.writestr("使用说明.txt", text.encode("utf-8-sig"))
    with zipfile.ZipFile(dest) as z:
        for name, sha in [(exe.name,exe_hash),(src.name,info["sha256"])]:
            with z.open(name) as f:
                if digest(f)!=sha:
                    raise ValueError(name)
    seal(dest)

if __name__=="__main__":
    value = seal(exe)
    build("JP","日服汉化",value)
    build("CN","国服反和谐",value)
