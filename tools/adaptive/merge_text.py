"""Rebase reviewed translations against an installed resource archive.

Only language keys and approved AVG slots can change. Shared Lua, voice event
names, binary tables, descriptors, command order and operands stay local.
The build ships the same archive and Lua codecs as the eight-layer builder.
"""
import hashlib
import json
import re
from collections import Counter

from arcx import Archive, path_id, verify_members
from lua53 import Chunk, Literal, trace, value
from literal_ops import leaves, patch, usages, verify_tree


def sha(data):
    return hashlib.sha256(data).hexdigest()


def require(condition, reason):
    if not condition:
        raise ValueError(str(reason))


def encode(item):
    return json.dumps(item, ensure_ascii=False, separators=(",", ":")).encode("utf8")


def table(data):
    def unique(pairs):
        result = dict(pairs)
        require(len(result) == len(pairs), "表中有重复字段")
        return result
    return json.loads(data, object_pairs_hook=unique)


def slots(script):
    """Record the exact location and original value of every table leaf."""
    return [[path, value(ref)] for path, ref in leaves(script)]


def script_signature(chunk):
    # A change only to chunk metadata is harmless. Never transfer translated
    # strings between unrelated scripts or infer dialogue order from line count.
    return sha(json.dumps(slots(trace(chunk.root)), ensure_ascii=False, separators=(",", ":"),
                          default=lambda b: {"bytes": b.hex()}).encode("utf8"))


def rebase_script(data, translated, rule):
    src, template = Chunk(data), Chunk(translated)
    require(script_signature(src) == rule["dialogue"], "剧情或选项内容已变更")
    before, localized = trace(src.root), trace(template.root)
    left, right = list(leaves(before)), list(leaves(localized))
    edits = {}
    for (path, old), (dest, new) in zip(left, right, strict=True):
        require(path == dest, "剧情结构不匹配")
        a, b = value(old), value(new)
        if a == b:
            continue
        require(isinstance(old, Literal) and isinstance(new, Literal) and
                isinstance(a, str) and isinstance(b, str) and
                not a.startswith(("vo_", "emoji_")) and
                not b.startswith(("vo_", "emoji_")), "剧情变量不匹配")
        require(edits.setdefault(old.pc, b) == b, "共享文本存在冲突")
    refs = usages(src.root)
    voice = {k: (c, refs[k]) for k, c in enumerate(src.root.constants)
             if c[0] in (4, 20) and c[1].startswith(b"vo_")}
    patch(src.root, edits)
    result = src.dump()
    final = Chunk(result)
    verify_tree(before, trace(final.root), edits)
    refs = usages(final.root)
    require(all((final.root.constants[k], refs[k]) == record for k, record in voice.items()),
            "语音常量或位置发生变化")
    return result


def substitutions(s):
    return Counter(re.findall(r"\{(\d+)\}", s))


def localized_table(src, donor, rules):
    require(isinstance(src, dict) and isinstance(donor, dict) and src.keys() == donor.keys(),
            "日文与简中语言表键名不一致")
    out = {}
    for key, ja in src.items():
        zh = donor[key]
        require(isinstance(ja, str) and isinstance(zh, str), key)
        if key in rules:
            item = rules[key]
            require(item["source"] == sha(encode([ja, zh])), f"已审定的特殊文案更新了 {key}")
            zh = item["text"]
        elif substitutions(ja) != substitutions(zh):
            raise ValueError(f"新增占位符差异 {key}")
        out[key] = zh
    require(rules.keys() <= out.keys(), "特殊文案被移除")
    return encode(out)


def rebase_bubbles(base, localized, rule):
    src, dst = table(base), table(localized)
    require(src.keys() == dst.keys(), "日配气泡事件列表变化")
    for event, row in src.items():
        voice = row["text"]["female_jp"]
        require(sha(encode([voice, row["time"].get("female_jp")])) == rule["events"][event],
                f"气泡时间或原文已变更 {event}")
        row["text"]["female_jp"] = dst[event]["text"]["female_jp"]
    return encode(src)


def compiled_archive(source, prepared, kind, names):
    original, output = Archive(source), Archive(prepared)
    require(list(original.rows) == list(output.rows), "基线归档成员不同")
    records = {}
    for key in original.rows:
        name = names.get(key, "")
        is_pair = name.startswith("language/ja_JP/") and kind == "tables"
        if not is_pair and original.read(key) == output.read(key):
            continue
        a, b = original.member(key), output.member(key)
        if a == b and not is_pair:
            continue
        rule = dict(original=sha(a), translated=sha(b), name=name)
        if kind == "lua":
            require("\\_jp\\" in name, ("unexpected script", key, name))
            rule["dialogue"] = script_signature(Chunk(a))
        elif is_pair:
            donor_id = path_id(name.replace("ja_JP", "zh_CN"))
            raw = original.member(donor_id)
            ja, zh, target = table(a), table(raw), table(b)
            exceptions = {q: dict(source=sha(encode([ja[q], zh[q]])), text=target[q])
                          for q in ja if target[q] != zh[q] or substitutions(ja[q]) != substitutions(zh[q])
                          or q in ("UIText.Login_Hint.1", "UIText.Settings_Account_GameRegistrationNumber.1")}
            require(localized_table(ja, zh, exceptions) == b, name)
            rule.update(donor=str(donor_id), donor_sha=sha(raw), exceptions=exceptions)
        else:
            require(name == "bubble/_jp/BubbleData.json", ("unknown table", name, key))
            rule["events"] = {k: sha(encode([v["text"]["female_jp"], v["time"].get("female_jp")]))
                              for k, v in table(a).items()}
            require(rebase_bubbles(a, b, rule) == b, name)
        records[str(key)] = rule
    return dict(kind=kind, records=records)


def adapt_archive(source, prepared, plan):
    live, package = Archive(source), Archive(prepared)
    edits = {}
    stats = Counter()
    for k, rule in plan["records"].items():
        key = int(k)
        require(key in live.rows, f"目标成员缺失 {rule['name']}")
        data = live.member(key)
        new = package.member(key)
        require(sha(new) == rule["translated"], f"预发内容损坏 {rule['name']}")
        if "donor" in rule:
            donor = live.member(int(rule["donor"]))
            if sha(data) != rule["original"] or sha(donor) != rule["donor_sha"]:
                new = localized_table(table(data), table(donor), rule["exceptions"])
                stats["updated_language_tables"] += 1
        elif sha(data) != rule["original"]:
            if plan["kind"] == "lua":
                new = rebase_script(data, new, rule)
                stats["rebased_scripts"] += 1
            else:
                new = rebase_bubbles(data, new, rule)
                stats["rebased_bubbles"] += 1
        if data != new:
            edits[key] = new
    # New shared code and non-language resources belong to the client. Refuse
    # a genuinely new AVG or language file for which this pack has no review.
    for key in live.rows.keys() - package.rows.keys():
        raw = live.member(key)
        if plan["kind"] == "lua" and raw.startswith(b"\x1bLua"):
            require(b"\\_jp\\" not in Chunk(raw).root.prefix, "末包新增了未审定的日文剧情")
        if plan["kind"] == "tables" and raw.startswith(b"{"):
            obj = table(raw)
            require(not obj or not all(isinstance(x, str) for x in obj.values()), "末包新增了未审定的语言表")
    result = live.rebuild(edits)
    rebuilt = Archive(result)
    verify_members(live, rebuilt, edits)
    for key in live.rows.keys() - edits.keys():
        require(live.read(key) == rebuilt.read(key), "非目标成员发生变化")
    stats.update(changed_members=len(edits), preserved_members=len(live.rows)-len(edits))
    return result, dict(stats)
