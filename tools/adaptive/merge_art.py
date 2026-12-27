"""UnityFS changes at object granularity, using the audited offline builder codecs."""
import hashlib
import json
import re
from collections import Counter, defaultdict

from merge_text import require, sha


def open_bundle(data):
    import UnityPy
    env = UnityPy.load(data)
    require(len(env.assets) == 1 and len(env.files) == 1, "资源包结构变化")
    asset = env.assets[0]
    require(asset.parent.signature == "UnityFS", "仅支持 UnityFS")
    return asset


def identity(asset):
    return [asset.name, str(asset.unity_version), asset.parent.version,
            [e.path for e in asset.externals]]


def layout(tex):
    return [tex.m_Width, tex.m_Height, tex.m_TextureFormat, tex.m_MipCount]


def texture(obj):
    tex = obj.read()
    return tex, tex.get_image_data()


def metadata(obj):
    tree = obj.read_typetree()
    tree.pop("m_StreamData", None)
    tree.pop("image data", None)
    return sha(json.dumps(tree, sort_keys=True, separators=(",", ":"),
                          default=lambda b: b.hex()).encode())


def fingerprint(obj):
    if obj.type.name == "Texture2D":
        return metadata(obj) + sha(texture(obj)[1])
    return sha(obj.get_raw_data())


def block_recipe(source, output):
    """Identify only the 4x4 BC7 blocks actually touched by the reviewed edit."""
    require(len(source) == len(output) and len(source) % 16 == 0, "BC7 大小异常")
    runs = []
    old = hashlib.sha256()
    for i in range(0, len(source), 16):
        if source[i:i+16] == output[i:i+16]:
            continue
        old.update(source[i:i+16])
        if runs and runs[-1][1] == i:
            runs[-1][1] += 16
        else:
            runs.append([i, i+16])
    return dict(runs=runs, expected=old.hexdigest())


def merge_blocks(source, output, rule):
    merged = bytearray(source)
    previous = hashlib.sha256()
    last = 0
    for start, end in rule["runs"]:
        require(last <= start < end <= len(source) == len(output) and start % 16 == end % 16 == 0,
                "贴图选区超出当前画布")
        previous.update(source[start:end])
        merged[start:end] = output[start:end]
        last = end
    require(previous.hexdigest() == rule["expected"], "官方更新与预发贴图选区重叠")
    return bytes(merged)


def inventory(asset):
    result = defaultdict(list)
    for i, obj in asset.objects.items():
        if obj.type.name in ("Texture2D", "Sprite"):
            result[(obj.type.name, obj.peek_name())].append(i)
    return result


def compile_art(original, prepared, region, mixed=(), neutral=None, chinese=None):
    a, b = open_bundle(original), open_bundle(prepared)
    require(a.objects.keys() == b.objects.keys() and identity(a) == identity(b), "美术包依赖或对象集合变化")
    edits = {}
    guard = {}
    targeted = set()
    for pid, obj in a.objects.items():
        other = b.objects[pid]
        cls = obj.type.name
        require(other.type.name == cls, str(pid))
        if cls == "Texture2D":
            if fingerprint(obj) == fingerprint(other):
                continue
        elif obj.get_raw_data() == other.get_raw_data():
            continue
        require(cls in ("Texture2D", "Sprite", "SpriteAtlas"), f"不支持的变化对象 {cls} {pid}")
        rule = dict(type=cls, name=obj.peek_name(), before=fingerprint(obj),
                    after=fingerprint(other), schema=obj.serialized_type.old_type_hash.hex())
        require(obj.serialized_type.old_type_hash == other.serialized_type.old_type_hash, rule["name"])
        if cls == "Texture2D":
            targeted.add(pid)
            src, raw = texture(obj)
            dst, replacement = texture(other)
            if (pid in mixed and layout(src) == layout(dst) and layout(src)[2:] == [25, 1]
                    and src.m_Width * src.m_Height == len(raw) == len(replacement)
                    and metadata(obj) == metadata(other)):
                rule["blocks"] = block_recipe(raw, replacement)
        edits[str(pid)] = rule
    require(bool(edits), "空白贴图计划")
    for pid, obj in a.objects.items():
        if str(pid) in edits:
            continue
        if obj.type.name == "Sprite":
            sprite = obj.read()
            if sprite.m_RD.texture.file_id == 0 and sprite.m_RD.texture.path_id in targeted:
                guard[str(pid)] = sha(obj.get_raw_data())
        elif obj.type.name == "SpriteAtlas" and any(x["type"] == "Texture2D" for x in edits.values()):
            guard[str(pid)] = sha(obj.get_raw_data())
    plan = dict(kind="art", region=region, identity=identity(a), edits=edits, guards=guard)
    if neutral and chinese:
        # A title that already exists in the JP neutral layer may acquire a
        # regional override in a small update. Allow only identical CN witnesses.
        n, c = open_bundle(neutral), open_bundle(chinese)
        exposed, ni, ci = inventory(a), inventory(n), inventory(c)
        plan["titles"] = {}
        for key, ids in ni.items():
            typ, name = key
            if typ != "Texture2D" or not re.fullmatch(r"zs_\d{5}_title_logo_lang", name or ""):
                continue
            if exposed.get(key) or len(ids) != 1 or len(ci.get(key, ())) != 1:
                continue
            donor, reference = n.objects[ids[0]], c.objects[ci[key][0]]
            if layout(donor.read()) == layout(reference.read()) and texture(donor)[1] == texture(reference)[1]:
                plan["titles"][name] = dict(pid=str(ids[0]), hash=fingerprint(donor))
    return plan


def inject_title(asset, neutral, names, name, info):
    from artwork_ops import ImageChops, _mesh, _fit, _payload
    n, s = names["Texture2D", name], names["Sprite", name]
    require(len(n) == len(s) == 1, f"标题贴图配对不唯一 {name}")
    witness = neutral.objects[int(info["pid"])]
    require(witness.peek_name() == name and fingerprint(witness) == info["hash"], f"标题供体变化 {name}")
    donor = witness.read()
    tex, sp = asset.objects[n[0]].read(), asset.objects[s[0]].read()
    shape = layout(tex)
    require(shape == layout(donor) and sp.m_RD.texture.path_id == n[0]
            and sp.m_RD.texture.file_id == 0, name)
    mask = _mesh(sp, sp.m_RD, (0, 0, *shape[:2]))
    image = donor.image.convert("RGBA")
    if ImageChops.subtract(image.getchannel("A"), mask).getbbox():
        tex.set_image(_fit(image, mask), shape[2], shape[3])
    else:
        _payload(tex, donor.get_image_data())
    tex.save()
    return n[0], sha(tex.get_image_data())


def adapt_art(original, prepared, plan, neutral=None):
    a, b = open_bundle(original), open_bundle(prepared)
    require(identity(a) == plan["identity"] == identity(b), "美术资源或依赖版本不兼容")
    stats = Counter()
    edits = {}
    for k, rule in plan["edits"].items():
        pid = int(k)
        obj, patch = a.objects.get(pid), b.objects.get(pid)
        require(obj is not None and patch is not None and
                obj.type.name == rule["type"] == patch.type.name and obj.peek_name() == rule["name"]
                and obj.serialized_type.old_type_hash.hex() == rule["schema"]
                and fingerprint(patch) == rule["after"], f"对象标识不匹配 {rule['name']}")
        current = fingerprint(obj)
        if current == rule["after"]:
            # The official update already made this edit. Do not rewrite it.
            stats["already_official"] += 1
        elif current == rule["before"]:
            edits[pid] = None
        else:
            require("blocks" in rule and current[:64] == rule["before"][:64],
                    f"末包改动了目标对象 {rule['name']}")
            edits[pid] = merge_blocks(texture(obj)[1], texture(patch)[1], rule["blocks"])
            stats["rebased_regions"] += 1
    for k, expected in plan["guards"].items():
        require(int(k) in a.objects and sha(a.objects[int(k)].get_raw_data()) == expected,
                f"精灵裁切或引用发生变化 {k}")
    certificates = {}
    for pid, override in edits.items():
        local, patch = a.objects[pid], b.objects[pid]
        if patch.type.name == "Texture2D":
            raw = override if override is not None else texture(patch)[1]
            tree = patch.read_typetree()
            tree["image data"] = raw
            tree["m_StreamData"].update(offset=0, size=0, path="")
            local.save_typetree(tree)
            certificates[pid] = sha(raw)
        else:
            local.set_raw_data(patch.get_raw_data())
        stats["changed_objects"] += 1
    if plan.get("titles"):
        names = inventory(a)
        wanted = {name: info for name, info in plan["titles"].items()
                  if names.get(("Texture2D", name))}
        if wanted:
            require(neutral is not None, "缺少日服中性字标")
            witness = open_bundle(neutral)
            for name, info in wanted.items():
                pid, fp = inject_title(a, witness, names, name, info)
                certificates[pid] = fp
                stats["new_titles"] += 1
    if not edits and not stats["new_titles"]:
        require(stats["already_official"] == len(plan["edits"]) > 0, "未确认全部目标")
        return original, dict(stats)
    if plan["region"] == "CN":
        from artwork_ops import compact
        compact(a)
    data = a.parent.save(packer="original")
    final = open_bundle(data)
    require(identity(final) == identity(a) and a.objects.keys() == final.objects.keys(),
            "美术包回读失败")
    for pid, reader in final.objects.items():
        if pid in certificates:
            require(sha(texture(reader)[1]) == certificates[pid], f"贴图回读异常 {pid}")
            continue
        src = b.objects[pid] if pid in edits else a.objects[pid]
        require(reader.type.name == src.type.name and fingerprint(reader) == fingerprint(src),
                f"对象回读异常 {pid}")
        stats["preserved_objects"] += int(pid not in edits)
    return data, dict(stats)



def whole_bundle(data):
    """Allow repacking of structurally sensitive bundles only if all members match."""
    asset = open_bundle(data)
    f = asset.parent
    members = [[k, v.flags, sha((v.reader if hasattr(v, "reader") else v).bytes)]
               for k, v in f.files.items()]
    return dict(kind="bundle", identity=identity(asset), player=f.version_player,
                engine=f.version_engine, members=members)


def compile_binding(original, prepared):
    src, dst = open_bundle(original), open_bundle(prepared)
    require(src.objects.keys() == dst.objects.keys() and identity(src) == identity(dst), "字体包不匹配")
    edits = {}
    for i, obj in src.objects.items():
        new = dst.objects[i]
        if obj.get_raw_data() == new.get_raw_data():
            continue
        require(obj.type.name == new.type.name == "MonoBehaviour", "需要手动复核的字体组件")
        x, y = obj.read_typetree(), new.read_typetree()
        fields = []
        for path in (["m_fontAsset"], ["m_sharedMaterial"], ["m_FontData", "m_Font"]):
            if path[0] not in x:
                continue
            a, b = x, y
            for part in path[:-1]:
                a, b = a[part], b[part]
            key = path[-1]
            if key in a and a[key] != b[key]:
                fields.append([path, a[key], b[key]])
                a[key] = b[key]
        require(x == y and len(fields) in (1, 2), "存在字体指针以外的修改")
        edits[str(i)] = dict(script=x["m_Script"], owner=x["m_GameObject"], fields=fields,
                             schema=obj.serialized_type.old_type_hash.hex())
    require(edits, "缺少字体组件")
    return dict(kind="bindings", identity=identity(src), edits=edits)


def adapt_binding(data, plan):
    a = open_bundle(data)
    require(identity(a) == plan["identity"], "字体包依赖已变")
    expected = {}
    for key, spec in plan["edits"].items():
        pid = int(key)
        obj = a.objects.get(pid)
        require(obj and obj.type.name == "MonoBehaviour" and
                obj.serialized_type.old_type_hash.hex() == spec["schema"], f"字体节点变动 {pid}")
        tree = obj.read_typetree()
        require(tree["m_Script"] == spec["script"] and tree["m_GameObject"] == spec["owner"],
                f"字体绑定对象已变 {pid}")
        for path, before, after in spec["fields"]:
            node = tree
            for part in path[:-1]:
                node = node[part]
            require(node[path[-1]] == before, f"字体引用已变 {pid}")
            node[path[-1]] = after
        expected[pid] = tree
        obj.save_typetree(tree)
    result = a.parent.save(packer="original")
    b = open_bundle(result)
    require(identity(a) == identity(b) and a.objects.keys() == b.objects.keys(), "字体包回读异常")
    for pid, obj in b.objects.items():
        if pid in expected:
            require(obj.read_typetree() == expected[pid], pid)
        else:
            require(obj.get_raw_data() == a.objects[pid].get_raw_data(), pid)
    return result, dict(font_components=len(expected), preserved_objects=len(b.objects)-len(expected))
