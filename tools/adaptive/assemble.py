"""Reproducible offline assembly from two independently built, audited resource sets."""
from __future__ import annotations
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from types import SimpleNamespace
from zipfile import ZipFile

import embed
from make_pack import make_plan
from seal import catalog_name, check, check_baseline, checksum, seal


HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]


def load(path):
    return json.loads(path.read_bytes())


def inspect(tag, args, review=None):
    home = args.baseline/("StellaSora_"+tag)
    other = args.baseline/("StellaSora_CN" if tag == "JP" else "StellaSora_JP")
    observed = load(args.snapshot/tag/"observation.json")
    maintenance = observed["maintenance"]
    check(type(maintenance) is bool and observed["region"] == tag, "invalid official snapshot")
    number = observed["diff"]
    name = catalog_name(number)
    raw = (home/"Persistent_Store/ss_win.mani").read_bytes()
    catalog_sha = hashlib.sha256(raw).hexdigest()
    check(catalog_sha == checksum(args.snapshot/tag/name), "the working catalog is not the observed official catalog")
    header = {}
    for line in raw.decode("utf-8-sig").splitlines():
        key, _, value = line.partition(":")
        if key in ("$GAME_VER", "$CLIENT_VER", "$CLIENT_VER_COMP_MODE", "$RES_VER", "$BIN_DIFF_PATCH_VER"):
            check(key not in header, f"duplicate catalog field {key}")
            header[key] = value
    check(header["$CLIENT_VER_COMP_MODE"] == "TARGET" and
          all(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", header[k]) for k in ("$GAME_VER", "$CLIENT_VER")) and
          re.fullmatch(r"[0-9]+", header["$RES_VER"]) and
          (number or header.get("$BIN_DIFF_PATCH_VER", "0") == "0"), "unexpected baseline")
    index = args.specs/f"index-{tag}.json"
    index_bytes = index.read_bytes()
    expected = dict(game_version=header["$GAME_VER"], client=header["$CLIENT_VER"], res_ver=header["$RES_VER"],
                    revision=observed["revision"], diff_no=number, catalog_sha256=catalog_sha,
                    index_sha256=hashlib.sha256(index_bytes).hexdigest())
    check_baseline(observed, dict(region=tag, **expected), maintenance=maintenance)
    if review is None:
        check(maintenance and (expected["game_version"], expected["client"]) == ("2.3.0", "2.0.0") and number > 0,
              "new game and client baselines require --review")
    else:
        approved = review.get(tag)
        # Old reviews were always made during maintenance. A live baseline
        # must be identified explicitly, even for a rebuild of an old pair.
        check(isinstance(approved, dict) and approved.get("maintenance", True) is maintenance and
              {k:v for k,v in approved.items() if k != "maintenance"} == expected and
              type(approved["diff_no"]) is int and type(approved["revision"]) is int,
              f"{tag} release does not match the reviewed version, catalog or target index")
    rows = json.loads(index_bytes)
    check(len(rows) > 0 and len(rows) == len({x["path"].casefold() for x in rows}), "target index")
    report = []
    for row in rows:
        path = row["path"]
        check(re.fullmatch(r"(Persistent_Store|StellaSora_Data|xtlr_Data)/[^:\\]+\.(arcx|unity3d|srt)", path)
              and ".." not in path.split("/"), "invalid target name")
        original = home/path
        one, two = args.first/tag/path, args.second/tag/path
        for file, root in ((original, home), (one, args.first), (two, args.second)):
            check(file.is_file() and file.resolve().is_relative_to(root.resolve()), f"missing or redirected {file}")
        check(not one.samefile(two), f"two independent copies required: {path}")
        check(checksum(original) == row["original_sha256"], f"original hash mismatch: {path}")
        digest = checksum(one)
        check(digest == checksum(two) and digest != row["original_sha256"], f"non-deterministic or empty edit: {path}")
        report.append(dict(path=path,layer=row["layer"],sha256=digest))
    (args.out/f"verified-{tag}.json").write_text(json.dumps(report, ensure_ascii=False, indent=1),encoding="utf8")
    print(tag, "verified against both builds", len(report),flush=True)
    return SimpleNamespace(index=index,root=home,donor=other,build=args.first/tag,game=header["$GAME_VER"],
                           reviewed_rows=rows, catalog_sha256=catalog_sha, verified=report,
                           client=header["$CLIENT_VER"],res=header["$RES_VER"],revision=observed["revision"],
                           diff=number,region=tag,maintenance=maintenance,dest=args.out/"builds"/tag/"resources.pack")


def run(args):
    check(not args.out.exists(), "choose a new output directory, frozen artifacts are immutable")
    for folder in (args.baseline, args.engine, args.specs, args.first, args.second, args.snapshot):
        check(folder.is_dir() and not args.out.resolve().is_relative_to(folder.resolve()),
              f"output must be outside each input: {folder}")
    check(os.environ.get("PYTHONHASHSEED") in ("1","2"), "set PYTHONHASHSEED to 1 or 2")
    args.out.mkdir(parents=True)
    review = load(args.review) if args.review else None
    if args.review:
        check(isinstance(review, dict) and review.keys() <= {"JP", "CN"}, "invalid --review region")
    targets = [inspect(tag, args, review) for tag in args.regions]
    runtime = args.out/"runtime.pack"
    embed.build(runtime,args.engine/"jp-loc/stella_loc",args.engine/"cn-uncensor/stella_uncensor",args.crt)
    engine = args.out/"runtime"
    with ZipFile(runtime) as z:
        # Only the archive we just produced is extracted here.
        z.extractall(engine)
    python = engine/"python.exe"
    opts = [str(python),"-B","-I","-X","utf8","-u"]
    subprocess.run([*opts, str(engine/"app/runtime.py"),"--self-test"],cwd=engine,check=True)
    sys.path.insert(0,str(engine/"app"))
    for t in targets:
        t.dest.parent.mkdir(parents=True)
        make_plan(t)
        output = args.out/("rule-check-"+t.region+".json")
        subprocess.run([*opts,str(HERE/"verify_rules.py"),str(t.dest),str(t.root),str(output)],
                       cwd=engine,check=True)
        subprocess.run(["pwsh.exe","-NoProfile","-NonInteractive","-File",str(HERE/"build.ps1"),
                        "-Builds",str(args.out/"builds"),"-Runtime",str(runtime),"-Regions",t.region],
                       cwd=REPO,check=True)
        seal(args.out/"builds",args.snapshot,args.out/"frozen",t.region,maintenance=t.maintenance)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ("baseline","engine","specs","first","second","snapshot","out","crt"):
        parser.add_argument("--"+key,type=lambda s:Path(s).resolve(),required=True)
    parser.add_argument("--regions",choices=("JP","CN"),nargs="+",default=["JP","CN"])
    parser.add_argument("--review", type=Path, help="JSON object with approved game/client, catalog and index hashes per region")
    run(parser.parse_args())
