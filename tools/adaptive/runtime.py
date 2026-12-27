"""Prepare a local schema-1 release in a private directory. Never edits game files."""
import gc
import hashlib
import json
import re
import sys
import time
from pathlib import Path
from zipfile import ZipFile

from merge_text import adapt_archive, require, sha
from merge_art import adapt_art, adapt_binding, whole_bundle

HOT = "Persistent_Store/"
BUNDLES = HOT + "AssetBundles/"


def file_path(root, rel):
    require(isinstance(rel, str) and "\\" not in rel and ":" not in rel and
            all(v not in (".", "..", "") and not v.endswith((" ", ".")) for v in rel.split("/")),
            "非法相对路径")
    p = root.joinpath(*rel.split("/"))
    require(p.resolve().is_relative_to(root) and not p.is_symlink() and
            not any(x.is_junction() or x.is_symlink() for x in p.parents if x != root and root in x.parents),
            f"路径含有重定向 {rel}")
    return p


def catalogue(raw):
    rows = {}
    for line in raw.decode("utf-8-sig").splitlines():
        if not line or line[0] in "#$":
            continue
        fields = line.split("|")
        require(len(fields) == 5, "游戏资源清单格式错误")
        name, md, size, marker, _ = fields
        if not name.endswith((".unity3d", ".arcx", ".srt")):
            continue
        folder = {"@TAB": "Tables", "@SCR": "Scripts", "@VID": "Videos"}.get(marker)
        if folder is None and marker.isdigit() and name.endswith(".unity3d"):
            folder = "AssetBundles"
        require(folder and re.fullmatch("[0-9a-fA-F]{32}", md) and size.isdigit(), name)
        path = f"{HOT}{folder}/{name}"
        require(path not in rows, "资源清单内路径重复")
        rows[path] = md.lower(), int(size)
    return rows


def original(data, catalog, rel):
    require(rel in catalog and (hashlib.md5(data).hexdigest(), len(data)) == catalog[rel],
            f"{rel} 与当前官方原件不一致。请先还原旧补丁，或用官方修复功能恢复原件。")


def routes(plan, game, cat):
    files = {r["path"]: r for r in plan["files"]}
    require(len(files) == len(plan["files"]), "重复的预发资源")
    for rel, item in files.items():
        if not rel.startswith(HOT) and "/InstallResource/" in rel and rel.endswith(".unity3d"):
            hot = BUNDLES + rel.split("/")[-1]
            if hot not in files and file_path(game, hot).exists():
                require(hot in cat and hot not in plan["preexisting_hot"], f"无法确定热更优先级 {hot}")
                layer = item["layer"].replace("_install", "_persistent")
                yield hot, {**item, "layer": layer}
                if plan["region"] == "CN":
                    continue
            elif hot not in files:
                # Installation assets can be superseded by a mandatory hot
                # file. Never silently use stale data if that file is missing.
                require(hot in cat, f"官方清单缺少对应资源 {hot}")
                item = {**item, "fallback_for": hot}
        yield rel, item


def prepare(package, game, out, args):
    require(not game.is_relative_to(out) and not out.is_relative_to(game), "输出目录与游戏目录必须独立")
    require(out.is_dir() and not any(out.iterdir()), "临时目录非空")
    raw = file_path(game, HOT + "ss_win.mani").read_bytes()
    require(sha(raw) == args["local_sha256"], "准备期间游戏版本发生变化")
    cat = catalogue(raw)
    plan = json.loads(package.read("plan.json"))
    region = args["region"]
    require(plan["schema"] == 1 and region == plan["region"] and region in ("JP", "CN") and
            args["game_version"] == plan["game_version"], "预发包区服或版本错误")
    records, report = [], []
    todo = list(routes(plan, game, cat))
    require(len({p.casefold() for p, _ in todo}) == len(todo), "目标重名")
    for i, (rel, item) in enumerate(todo):
        dst = file_path(out, "payload/"+rel)
        src = file_path(game, rel)
        require(src.is_file() and src.stat().st_size <= 512*1024*1024, f"缺少完整原件 {rel}")
        data = src.read_bytes()
        if rel.startswith(HOT):
            original(data, cat, rel)
        if "fallback_for" in item:
            hot = item["fallback_for"]
            require((hashlib.md5(data).hexdigest(), len(data)) == cat[hot],
                    f"尚未下载最新热更文件 {hot}。请完成更新，或先用原工具还原旧补丁。")
        before = sha(data)
        template = package.read("payload/"+item["path"])
        require(len(template) == item["patched_size"] and sha(template) == item["patched_sha256"],
                f"预发包损坏 {rel}")
        mode = "direct"
        stats = {}
        if before == item["original_sha256"]:
            result = template
        elif rel.startswith(HOT) and before == item["patched_sha256"]:
            # Checked against the current official catalog above.
            mode, result = "official", data
        else:
            require(rel.startswith(HOT), f"安装层原件不符 {rel}。请先还原旧补丁或修复游戏。")
            rule = item["rule"]
            mode = rule["kind"]
            print("正在合并官方更新", rel.split("/")[-1], flush=True)
            try:
                if mode in ("lua", "tables"):
                    result, stats = adapt_archive(data, template, rule)
                elif mode == "bindings":
                    result, stats = adapt_binding(data, rule)
                elif mode == "bundle":
                    require(whole_bundle(data) == rule, "复杂依赖包内部数据有变化，已停止")
                    result, stats = template, {"identical_members": len(rule["members"])}
                elif mode == "art":
                    neutral = None
                    if rule.get("titles"):
                        dep = rel.replace(".jp.unity3d", ".unity3d")
                        neutral = file_path(game, dep).read_bytes()
                        original(neutral, cat, dep)
                    result, stats = adapt_art(data, template, rule, neutral)
                else:
                    raise ValueError("此资源涉及结构变化，不能直接覆盖")
            except Exception as exc:
                raise ValueError(f"无法安全合并 {rel}，{exc}") from exc
            gc.collect()
        after = sha(result)
        if before == after:
            require(rel.startswith(HOT) and (mode == "official" or (
                    mode == "art" and stats.get("already_official", 0) == len(item["rule"]["edits"]) > 0)),
                    f"未生成有效修改 {rel}")
            mode = "official"
            print("官方已满足该目标，保留原件", rel.split("/")[-1], flush=True)
        else:
            dst.parent.mkdir(parents=True, exist_ok=True)
            with dst.open("xb") as f:
                f.write(result)
            records.append(dict(path=rel, layer=item["layer"], original_sha256=before,
                                patched_sha256=after, patched_size=len(result)))
        report.append(dict(path=rel, mode=mode, layer=item["layer"], original_sha256=before,
                           patched_sha256=after, redirected=item["path"] != rel, **stats))
        if (i+1) % 30 == 0 or i+1 == len(todo):
            print(f"已核对并准备 {i+1}/{len(todo)}", flush=True)
        del data, result, template
    require(sha(file_path(game, HOT + "ss_win.mani").read_bytes()) == args["local_sha256"],
            "资源清单发生变化，请退出游戏后重试")
    output = dict(manifest_version=1, game_version=plan["game_version"], res_ver=args["res_ver"],
                  server_revision=args["server_revision"], files=records)
    for name, obj in (("manifest.json", output), ("merge.json", report)):
        with (out/name).open("x", encoding="utf8") as f:
            json.dump(obj, f, ensure_ascii=False, indent=1)


def main():
    if sys.argv[1:] == ["--self-test"]:
        from artwork_ops import compact
        import UnityPy
        from UnityPy.export import Texture2DConverter
        import lz4.block, xxhash, xxtea
        print("runtime ok", sys.version.split()[0], UnityPy.__version__)
        return
    package, game, out, job = (Path(arg).resolve(strict=True) for arg in sys.argv[1:])
    start = time.monotonic()
    with ZipFile(package) as source:
        prepare(source, game, out, json.loads(job.read_bytes()))
    print("准备完成，用时 %.1f 秒" % (time.monotonic() - start), flush=True)


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        print("预检未通过。"+str(e), file=sys.stderr)
        sys.exit(2)
