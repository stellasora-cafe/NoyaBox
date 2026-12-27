"""Small targeted, data-only tests of the real runtime's selection rules."""
import hashlib
import json
from pathlib import Path
import sys
import tempfile
from zipfile import ZipFile

from merge_art import adapt_art, fingerprint, open_bundle, texture
from merge_text import require, sha
from runtime import BUNDLES, prepare, routes


def rejects(fn, word):
    try:
        fn()
    except ValueError as exc:
        require(word in str(exc), exc)
    else:
        raise AssertionError("expected refusal " + word)


class SingleFile:
    def __init__(self, item, template, game_version):
        self.name = item["path"]
        self.template = template
        self.plan = json.dumps(dict(schema=1, game_version=game_version, region="CN", files=[item],
                                    preexisting_hot=[])).encode()

    def read(self, path):
        if path == "plan.json":
            return self.plan
        require(path == "payload/"+self.name, path)
        return self.template


def isolated_case(game, dest, item, template, data, game_version):
    path = game/item["path"]
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    cat = f"{path.name}|{hashlib.md5(data).hexdigest()}|{len(data)}|357|\n".encode()
    (game/"Persistent_Store/ss_win.mani").write_bytes(cat)
    dest.mkdir()
    prepare(SingleFile(item, template, game_version), game, dest,
            dict(region="CN", local_sha256=sha(cat), res_ver="123", server_revision=1, game_version=game_version))
    report = json.loads((dest/"merge.json").read_bytes())[0]
    require(not (dest/"payload"/item["path"]).exists() and not json.loads((dest/"manifest.json").read_bytes())["files"]
            and report["mode"] == "official" and path.read_bytes() == data, "official resource overwritten")
    return report


def main(pack_path, baseline, report_path):
    with ZipFile(pack_path) as pack:
        plan = json.loads(pack.read("plan.json"))
        require(plan["region"] == "CN", "expected CN art package")
        row = next((x for x in plan["files"] if x["layer"] == "disc" and x["path"].startswith(BUNDLES)
                    and x["rule"]["kind"] == "art" and len(x["rule"]["edits"]) == 1), None)
        require(row is not None, "review a new single-texture conflict case for this baseline")
        prepared = pack.read("payload/"+row["path"])
        rule = row["rule"]
    base = (baseline/row["path"]).read_bytes()
    require(sha(base) == row["original_sha256"] and sha(prepared) == row["patched_sha256"], "baseline mismatch")
    require(len(rule["edits"]) == 1, "disc target count")
    pid = int(next(iter(rule["edits"])))
    local = open_bundle(base)
    template = open_bundle(prepared)
    obj = local.objects[pid]
    downloaded = texture(template.objects[pid])[1]
    tree = template.objects[pid].read_typetree()
    tree["image data"] = downloaded
    tree["m_StreamData"].update(offset=0, size=0, path="")
    obj.save_typetree(tree)
    upstream = local.parent.save(packer="original")
    require(upstream != prepared and sha(upstream) != sha(base), "independent upstream variant")
    require(fingerprint(open_bundle(upstream).objects[pid]) == rule["edits"][str(pid)]["after"], "upstream object")
    result, metrics = adapt_art(upstream, prepared, rule)
    require(metrics.get("already_official") == 1 and result == upstream, "unexpected mutation")
    tree["image data"] = downloaded[:-1]+bytes([downloaded[-1]^1])
    obj.save_typetree(tree)
    conflict = local.parent.save(packer="original")
    rejects(lambda: adapt_art(conflict, prepared, rule), "目标对象")
    with tempfile.TemporaryDirectory(prefix="ss-adaptive-test-") as td:
        lab = Path(td).resolve()
        game = lab/"mock"
        first = isolated_case(game, lab/"exact", row, prepared, prepared, plan["game_version"])
        second = isolated_case(game, lab/"object", row, prepared, upstream, plan["game_version"])
        for tag in ("JP", "CN"):
            sub = game/("routing-"+tag)
            rel = "fake_Data/StreamingAssets/InstallResource/ui.unity3d"
            entry = dict(path=rel, layer="ui_art_install" if tag == "JP" else "icons")
            hot = BUNDLES+"ui.unity3d"
            test = dict(region=tag, files=[entry], preexisting_hot=[])
            rejects(lambda: list(routes(test, sub, {})), "缺少对应资源")
            cat = {hot: ("hash", 1)}
            require(list(routes(test, sub, cat))[0][1].get("fallback_for") == hot, "absent override not checked")
            local_file = sub/hot
            local_file.parent.mkdir(parents=True)
            local_file.write_bytes(b"x")
            paths = list(routes(test, sub, cat))
            require([path for path, _ in paths] == ([hot, rel] if tag == "JP" else [hot]), "override routing")
            require(paths[0][1]["layer"] == ("ui_art_persistent" if tag == "JP" else "icons"), "override layer")
            rejects(lambda: list(routes(test, sub, {})), "优先级")
    summary = dict(exact=first, object=second, conflict_rejected=True, routing=["JP","CN"])
    report_path.write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf8")
    print("PASS", summary)


if __name__ == "__main__":
    main(*map(Path, sys.argv[1:]))
