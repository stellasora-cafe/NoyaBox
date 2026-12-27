"""Compile a version-specific patch package from a reviewed official baseline."""
import argparse
from collections import Counter
import gc
import json
from pathlib import Path
import sys
import time
from zipfile import ZipFile, ZIP_STORED
from embed import write


def read(path):
    return json.loads(path.read_bytes())


def make_plan(args):
    from merge_text import compiled_archive, require, sha
    from merge_art import compile_art, compile_binding, whole_bundle, open_bundle
    from runtime import catalogue, original
    tag = args.region
    plan = dict(schema=1, region=tag, game_version=args.game, client=args.client,
                res_ver=args.res, revision=args.revision, diff_no=args.diff, files=[])
    raw = (args.root/"Persistent_Store/ss_win.mani").read_bytes()
    catalog = catalogue(raw)
    for key, val in (("$RES_VER", args.res), ("$CLIENT_VER", args.client), ("$GAME_VER", args.game)):
        require(f"{key}:{val}" in raw.decode("utf-8-sig").splitlines(), key)
    plan["catalog_sha256"] = sha(raw)
    if hasattr(args, "reviewed_rows"):
        require(plan["catalog_sha256"] == args.catalog_sha256, "catalog changed after review")
        targets = args.reviewed_rows
    else:
        targets = read(args.index)
    plan["preexisting_hot"] = []
    for item in targets:
        path = item["path"]
        if "/InstallResource/" in path and path.endswith(".unity3d"):
            hot = "Persistent_Store/AssetBundles/"+Path(path).name
            if (args.root/hot).is_file():
                plan["preexisting_hot"].append(hot)
                require(any(x["path"] == hot for x in targets), f"未覆盖热更资源 {hot}")
    require(len(set(x["path"].casefold() for x in targets)) == len(targets), "duplicate target")
    start = time.monotonic()
    tmp = args.dest.with_suffix(".partial")
    with ZipFile(tmp, "w", allowZip64=True) as package:
        for i, spec in enumerate(targets):
            rel = spec["path"]
            require("/" in rel and ".." not in rel and "\\" not in rel
                    and rel.startswith(("StellaSora_Data/", "xtlr_Data/", "Persistent_Store/"))
                    and rel.endswith((".arcx", ".unity3d", ".srt")), rel)
            base = (args.root/rel).read_bytes()
            prepared = (args.build/rel).read_bytes()
            before, after = sha(base), sha(prepared)
            require(before == spec["original_sha256"] and after != before, rel)
            if hasattr(args, "verified"):
                require(after == args.verified[i]["sha256"], "build changed after verification: "+rel)
            if rel.startswith("Persistent_Store/"):
                original(base, catalog, rel)
            layer = spec["layer"]
            mode = spec["mode"]
            print(i+1, len(targets), mode, rel, round(time.monotonic()-start, 1), flush=True)
            if mode in ("lua", "tables"):
                rule = compiled_archive(base, prepared, mode, {int(k): v for k,v in spec["names"].items()})
            elif mode == "art":
                neutral = chinese = None
                if tag == "JP" and rel.startswith("Persistent_Store/AssetBundles/icon-"):
                    name = rel.replace(".jp.", ".")
                    neutral = (args.root/name).read_bytes()
                    chinese = (args.donor/name).read_bytes()
                    original(neutral, catalog, name)
                    original(chinese, catalogue((args.donor/"Persistent_Store/ss_win.mani").read_bytes()), name)
                mixed = set(spec.get("mixed", ()))
                # Share one atlas with unrelated UI elements. Limit edits to
                # changed BC7 blocks and keep all other official artwork.
                if tag == "JP":
                    mixed.update(pid for pid, obj in open_bundle(base).objects.items()
                                 if obj.type.name == "Texture2D" and
                                 (obj.peek_name() or "").startswith("sactx-"))
                rule = compile_art(base, prepared, tag, mixed=mixed,
                                   neutral=neutral, chinese=chinese)
            elif mode == "bindings":
                rule = compile_binding(base, prepared)
            elif mode == "bundle":
                rule = whole_bundle(base)
            else:
                require(mode == "exact", mode)
                rule = dict(kind="exact")
            record = dict(path=rel, layer=layer, original_sha256=before,
                          patched_sha256=after, patched_size=len(prepared), rule=rule)
            plan["files"].append(record)
            # The resource bundles are already encoded. The outer distribution
            # zip handles any remaining repetitions in the fast path payloads.
            write(package, "payload/"+rel, prepared, ZIP_STORED)
            del prepared, base
            if i % 4 == 0:
                gc.collect()
        write(package, "plan.json", json.dumps(plan, separators=(",", ":"), ensure_ascii=False,
                                                sort_keys=True).encode())
    with ZipFile(tmp) as package:
        require(package.testzip() is None and read_from_zip(package) == plan, "ZIP verification")
    tmp.replace(args.dest)
    print("OK", tag, args.dest.stat().st_size, Counter(x["rule"]["kind"] for x in plan["files"]))


def read_from_zip(package):
    return json.loads(package.read("plan.json"))


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    for k in ("root", "donor", "build", "index", "app", "dest"):
        ap.add_argument("--"+k, type=Path, required=True)
    for k in ("game", "client", "res", "region"):
        ap.add_argument("--"+k, required=True)
    for k in ("revision", "diff"):
        ap.add_argument("--"+k, type=int, required=True)
    options = ap.parse_args()
    sys.path.insert(0, str(options.app))
    make_plan(options)
