"""Exercise the slow merge paths on a clean, isolated baseline.

Run with the extracted package's Python in isolated mode. No clients, network or
game writes. Variants live in memory and are never accepted as official inputs.
"""
from collections import Counter
import gc
import json
from pathlib import Path
import sys
import time
from zipfile import ZipFile

from merge_text import (Archive, adapt_archive, encode, localized_table,
                        rebase_script, require, sha, table)
from merge_art import (adapt_art, adapt_binding, fingerprint, open_bundle,
                       texture, whole_bundle)


def must_refuse(fn, reason):
    try:
        fn()
    except ValueError as exc:
        require(reason in str(exc), f"unexpected rejection {exc}")
        return
    raise AssertionError("expected rejection " + reason)


def modify(data, pos):
    return data[:pos] + bytes([data[pos] ^ 1]) + data[pos+1:]


def replace_texture(base, pid, raw):
    asset = open_bundle(base)
    obj = asset.objects[pid]
    tree = obj.read_typetree()
    tree["image data"] = raw
    tree["m_StreamData"].update(offset=0, size=0, path="")
    obj.save_typetree(tree)
    return asset.parent.save(packer="original")


def exercise_blocks(base, template, rule, neutral):
    for k, edit in rule["edits"].items():
        if "blocks" not in edit:
            continue
        pid = int(k)
        orig = texture(open_bundle(base).objects[pid])[1]
        final = texture(open_bundle(template).objects[pid])[1]
        runs = edit["blocks"]["runs"]
        if not runs or runs[-1][1] == len(orig) and runs[0][0] == 0 and len(runs) == 1:
            continue
        free = 0 if runs[0][0] else runs[0][1]
        used = runs[0][0]
        require(not any(a <= free < b for a, b in runs), "expected a free block")
        fresh = replace_texture(base, pid, modify(orig, free+13))
        out, metrics = adapt_art(fresh, template, rule, neutral)
        delivered = texture(open_bundle(out).objects[pid])[1]
        require(delivered == modify(final, free+13) and metrics.get("rebased_regions") == 1,
                "lost upstream edit outside target")
        overlap = replace_texture(base, pid, modify(orig, used+13))
        must_refuse(lambda: adapt_art(overlap, template, rule, neutral), "重叠")
        return dict(name=edit["name"], untouched_offset=free, collision_offset=used,
                    preserved=True, rejected_overlap=True)
    return None


def variant_text(base, template, rule):
    archive = Archive(base)
    edits = {}
    if rule["kind"] == "tables":
        key, record = next((int(k), v) for k, v in rule["records"].items()
                           if "donor" in v and not v["exceptions"])
        donor = int(record["donor"])
        for i, text in ((key, "例 {0}"), (donor, "追加示例 {0}")):
            before = table(archive.member(i))
            before["offline.synthetic"] = text
            edits[i] = encode(before)
        out, metrics = adapt_archive(archive.rebuild(edits), template, rule)
        delivered = Archive(out)
        require(table(delivered.member(key))["offline.synthetic"] == "追加示例 {0}"
                and delivered.member(donor) == edits[donor], "new local language pair missing")
        must_refuse(lambda: localized_table({"k": "{0}"}, {"k": "{1}"}, {}), "占位符")
        must_refuse(lambda: localized_table({"k": "A"}, {"n": "A"}, {}), "键名")
        return dict(**metrics, new_pair=True, rejected_placeholder=True, rejected_key=True)
    key, record = next((int(k), v) for k, v in rule["records"].items())
    live, dest = archive.member(key), Archive(template).member(key)
    # Re-evaluate a changed script's slots without relying on the fast path.
    require(rebase_script(live, dest, record) == dest, "unaltered slots")
    must_refuse(lambda: rebase_script(live, dest, dict(record, dialogue="invalid")), "剧情")
    # Use a different shared member as a marker. The game never executes it.
    other = [i for i in archive.rows if str(i) not in rule["records"]][:6]
    left, right = other[-2:]
    require(archive.member(left) != archive.member(right), "test members are identical")
    edits[left] = archive.member(right)
    out, metrics = adapt_archive(archive.rebuild(edits), template, rule)
    delivered = Archive(out)
    require(delivered.member(left) == edits[left] and delivered.member(key) == dest, "lost shared member")
    return dict(**metrics, retained_shared_change=True, rejected_unseen_dialogue=True)


def verify_one(package, root, row, test_block):
    path, rule = row["path"], row["rule"]
    kind = rule["kind"]
    base = (root/path).read_bytes()
    target = package.read("payload/"+path)
    require(sha(base) == row["original_sha256"] and sha(target) == row["patched_sha256"], path)
    if kind == "exact":
        return {"exact_only": True}
    if kind == "bundle":
        require(whole_bundle(base) == rule, path)
        return {"pinned_members": len(rule["members"])}
    if kind in ("tables", "lua"):
        return variant_text(base, target, rule)
    if kind == "bindings":
        out, metrics = adapt_binding(base, rule)
    else:
        require(kind == "art", kind)
        neutral = (root/path.replace(".jp.", ".")).read_bytes() if rule.get("titles") else None
        out, metrics = adapt_art(base, target, rule, neutral)
        if test_block:
            metrics["variant"] = exercise_blocks(base, target, rule, neutral)
    if out != target:
        # Repacking can change offsets or the compression stream. Compare each
        # object and texture payload independently instead of guessing equivalence.
        a, b = open_bundle(out), open_bundle(target)
        require(a.objects.keys() == b.objects.keys(), "object list")
        for key, obj in a.objects.items():
            require(fingerprint(obj) == fingerprint(b.objects[key]), (path, key, obj.type.name))
    metrics["byte_equal"] = out == target
    return metrics


def verify_all(pack, root, report):
    results = {}
    start = time.monotonic()
    count = Counter()
    tested_block = False
    with ZipFile(pack) as package:
        plan = json.loads(package.read("plan.json"))
        for item in plan["files"]:
            rel = item["path"]
            try:
                row = verify_one(package, root, item, not tested_block)
            except Exception as e:
                import traceback
                traceback.print_exc()
                print("FAIL", rel, str(e), flush=True)
                row = dict(error=str(e))
                count["failed"] += 1
            if row.get("variant"):
                tested_block = True
                print("variant", rel, row["variant"], flush=True)
            row["kind"] = item["rule"]["kind"]
            count[row["kind"]] += 1
            results[rel] = row
            if len(results) % 5 == 0:
                gc.collect()
                print(len(results), rel, round(time.monotonic()-start, 2), flush=True)
    report.write_text(json.dumps(dict(totals=count, results=results), indent=1, ensure_ascii=False), encoding="utf8")
    print("done", dict(count), "block tested", tested_block)
    require(tested_block and not count["failed"], "one or more checks failed")


if __name__ == "__main__":
    verify_all(*map(Path, sys.argv[1:]))
