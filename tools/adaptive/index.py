"""Derive release inputs from reviewed JP or CN builder plans. Run each in a fresh process."""
from __future__ import annotations

import argparse
import json
from pathlib import Path
import sys


def jp_specs():
    from stella_loc import env, arcx, patch_ui_art as ui
    groups = ui._plan()
    for layer, paths in env.LAYERS.items():
        for path in paths:
            row = dict(path=path.as_posix(), original_sha256=env.ORIGINAL_HASHES[path], layer=layer, mode="exact")
            if layer == "lua":
                row.update(mode=layer, names={str(int(v["JP"]["hash"], 16)): name
                                             for name,v in arcx.inventory("lua.json").items() if "JP" in v})
            elif layer == "tables":
                row.update(mode=layer, names={str(int(k, 16)): name for region,k,_,name,_ in arcx.inventory("tables.json")
                                             if region == "JP" and name})
                name = "bubble/_jp/BubbleData.json"
                row["names"][str(arcx.path_id(name))] = name
            elif layer in env.UI_ART_LAYERS.values():
                kind = "P" if layer == "ui_art_persistent" else "I"
                row.update(mode="art", mixed=[int(rec["jp_id"]) for rec in groups[kind,path.name]
                                              if rec.get("method") in ("rect_composite", ui.ROUND2_RECT)])
            elif layer in ("fonts_persistent","fonts_install"):
                row["mode"] = "bundle" if path.name == "font.unity3d" else "bindings"
            yield row


def cn_specs():
    from stella_uncensor import env
    if env.SHADOWED:
        raise ValueError("resolve the CN load order before creating the index")
    for key, job in env.PLAN.items():
        yield dict(path=env.FILES[key]["cn"]["path"], original_sha256=job["cn_sha256"],
                   layer=env.DOMAINS[job["domain"]], mode="bundle" if "graft" in job else "art",
                   mixed=[int(t["cn_id"]) for t in job["textures"] if t.get("rects")])


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("region",choices=["JP","CN"])
    cli.add_argument("engine",type=Path)
    cli.add_argument("out",type=Path)
    args = cli.parse_args()
    jp = args.region=="JP"
    root = args.engine/("jp-loc" if jp else "cn-uncensor")
    if not root.is_dir():
        raise ValueError("supply the parent of both audited builder directories")
    sys.path.insert(0, str(root.resolve()))
    records = sorted(jp_specs() if jp else cn_specs(),key=lambda row:row["path"])
    if not records or len(records) != len({r["path"].casefold() for r in records}):
        raise ValueError("empty plan or duplicate targets")
    args.out.mkdir(parents=True,exist_ok=True)
    target = args.out/f"index-{args.region}.json"
    with target.open("x",encoding="utf8") as f:
        json.dump(records, f, ensure_ascii=False, indent=1)
    print(args.region,len(records),target)
