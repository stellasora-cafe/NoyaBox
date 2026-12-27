"""Export versioned game-profile artwork and localized indexes from local installs."""

import argparse
from collections import defaultdict
from dataclasses import dataclass
import gc
import hashlib
from io import BytesIO
import json
from pathlib import Path
import re

from PIL import Image, ImageChops

from arcx import Archive, read_table
from extract import RARITY, _game_install_ancestor, gacha_rows, write_bytes


LANGUAGES = {
    "cn": ("zh_CN", ""), "bili": ("zh_CN", ""), "jp": ("ja_JP", "jp"),
    "intl": ("en_US", "en"), "tw": ("zh_TW", "tw"), "kr": ("ko_KR", "kr"),
}
TABLE = "data.arcx"
COMMON = "ui_commonex.unity3d"
# FriendEx/HonorTitleCtrl uses these atlas suffixes for the StarGroup codes.
STAR_ICONS = {1: 0, 2: 2, 3: 1, 4: 4, 5: 3, 6: 5, 75: 74, 99: 100}


@dataclass(frozen=True)
class Source:
    region: str
    file: Path
    sha256: str


def checked_inputs(games):
    """Modified installs may borrow only files that match their own manifest."""
    sources, versions, requests = {}, {}, {}
    for region, game in games.items():
        root = game / "Persistent_Store"
        lines = (root / "ss_win.mani").read_text("utf-8-sig").splitlines()
        headers = dict(line[1:].split(":", 1) for line in lines if line.startswith("$") and ":" in line)
        versions[region] = {"version": headers["GAME_VER"], "resourceVersion": headers["RES_VER"]}
        if not re.fullmatch(r"[0-9]+", headers["RES_VER"]):
            raise ValueError(f"{region}: invalid resource version")
        rows = {fields[0]: fields[1].lower() for line in lines if len(fields := line.split("|")) >= 3}
        suffix = LANGUAGES[region][1]
        names = [TABLE, COMMON] + [f"icon-{i:x}.unity3d" for i in range(16)]
        if suffix:
            names.extend(f"icon-{i:x}.{suffix}.unity3d" for i in range(16))
        requests[region] = {}
        for name in names:
            key = (name, rows[name])
            requests[region][name] = key
            file = root / ("Tables" if name == TABLE else "AssetBundles") / name
            if not file.is_file():
                continue
            # The application manifest stores MD5. Record SHA-256 for our own provenance.
            with file.open("rb") as stream:
                if hashlib.file_digest(stream, "md5").hexdigest() != key[1]:
                    continue
                stream.seek(0)
                source = Source(region, file, hashlib.file_digest(stream, "sha256").hexdigest())
                sources.setdefault(key, {})[region] = source
    result = {}
    for region, files in requests.items():
        chosen = {}
        for name, key in files.items():
            if key not in sources:
                raise ValueError(f"{region}: no verified source for {name}, previous export preserved")
            candidates = sources[key]
            chosen[name] = candidates.get(region) or candidates[sorted(candidates)[0]]
        result[region] = versions[region], chosen
    return result


def localized_items(archive, labels):
    items = {}
    for row in read_table(archive, "Character", id=1, name=2, visible=3, available=4, grade=5):
        if row.get("visible") and row.get("available"):
            items[row["id"]] = dict(name=labels["Character"][row["name"]], kind="traveler", rarity=RARITY[row["grade"]])
    discs = {r["id"] for r in read_table(archive, "Disc", id=1, visible=4, available=5)
             if r.get("visible") and r.get("available")}
    for row in read_table(archive, "Item", id=1, title=2, grade=7):
        if row["id"] in discs:
            items[row["id"]] = dict(name=labels["Item"][row["title"]], kind="disc", rarity=RARITY[row["grade"]])
    return items


def icon(path):
    return path.rsplit("/", 1)[-1].lower()


def title_rows(archive, labels):
    titles, groups = {}, {}
    for row in read_table(archive, "Honor", id=1, name=2, type=4, long=8, short=9):
        titles[row["id"]] = dict(name=labels.get(row["name"], ""), long=icon(row["long"]), short=icon(row["short"]))
        groups.setdefault(row["type"], []).append(row["id"])

    levels = defaultdict(list)
    for table in ("HonorCharacter", "HonorLevel", "DormHonorTitle"):
        dorm = table == "DormHonorTitle"
        if dorm and len(groups.get(5, [])) != 1:
            raise ValueError("cannot identify the dorm honor")
        fields = dict(level=1, long=3, short=4, stars=5) if dorm else dict(id=1, level=3, long=4, short=5, stars=6)
        for row in read_table(archive, table, repeated=("stars",), **fields):
            key = groups[5][0] if dorm else row["id"] // 100
            if key not in titles:
                raise ValueError(f"{table}: missing honor {key}")
            levels[key].append(row)
    for key, rows in levels.items():
        # Keep only the thresholds at which an icon or star group changes.
        variants, previous = [], None
        for row in sorted(rows, key=lambda r: r["level"]):
            stars = row.get("stars", [])
            if len(stars) > 5:
                raise ValueError(f"{key}: more than five honor icons")
            state = dict(long=icon(row["long"]), short=icon(row["short"]),
                         starIcons=[STAR_ICONS[star] for star in stars])
            if previous != state:
                variants.append(dict(level=row["level"], **state))
                previous = state
        titles[key]["levels"] = variants
    return titles


def catalog(region, archive):
    locale = LANGUAGES[region][0]
    labels = {table: json.loads(archive.member(f"language/{locale}/{table}.json"))
              for table in ("Character", "Item", "Gacha", "Title", "Honor")}
    epithets = {}
    for row in read_table(archive, "Title", id=1, item=2, desc=4):
        epithets[row["id"]] = epithets[row["item"]] = labels["Title"][row["desc"]]
    items = localized_items(archive, labels)
    avatars = {r["id"]: icon(r["icon"]) for r in read_table(archive, "PlayerHead", id=1, icon=12)}
    frames = {r["id"]: icon(r["icon"]) for r in read_table(archive, "PlayerHeadFrame", id=1, icon=6)}
    cards = {r["id"]: icon(r["icon"]) + "_xl" for r in read_table(archive, "CharacterSkin", id=1, char=5, icon=18)
             if r["char"] in items}
    for row in read_table(archive, "Character", id=1, skin=6):
        if row["id"] in items:
            cards[row["id"]] = cards[row["skin"]]
            avatars.setdefault(row["id"], avatars[row["skin"]])
    return dict(schema=1, region=region, items=items, avatars=avatars, frames=frames, cards=cards,
                epithets=epithets, titles=title_rows(archive, labels["Honor"]),
                banners={r["id"]: labels["Gacha"][r["name"]] for r in gacha_rows(archive)})


def restore_canvas(image, size, offset):
    """Unity sprite offsets are measured from the lower left, Pillow uses the top left."""
    x, y = map(round, offset)
    top = size[1] - y - image.height
    if min(x, top) < 0 or x + image.width > size[0] or top + image.height > size[1]:
        raise ValueError(f"sprite {image.size} at {offset} extends outside {size}")
    result = Image.new("RGBA", size)
    result.paste(image, (x, top))
    return result


def sprite_image(sprite):
    rect = sprite.m_Rect
    size = round(rect.width), round(rect.height)
    data = sprite.m_RD
    # Even standalone textures have compression bleed outside the render mesh.
    # UnityPy clips to the sprite, then restore the source rect's transparent border.
    image = sprite.image.convert("RGBA")
    if image.size == size:
        return image
    if sprite.m_SpriteAtlas:
        atlas = sprite.m_SpriteAtlas.deref_parse_as_object()
        data = next(v for k, v in atlas.m_RenderDataMap if k == sprite.m_RenderDataKey)
    return restore_canvas(image, size, (data.textureRectOffset.x, data.textureRectOffset.y))


def sprites(source):
    import UnityPy

    with source.file.open("rb") as stream:
        env = UnityPy.load(stream)
        if source.file.name == COMMON:
            for obj in env.objects:
                if obj.type.name == "Sprite" and re.fullmatch(r"zs_honor_level_[0-9]+", name := obj.peek_name() or ""):
                    yield name, sprite_image(obj.read())
        else:
            for path, obj in env.container.items():
                path = path.lower()
                if obj.type.name != "Sprite" or "/icon/" not in path:
                    continue
                name = Path(path).stem
                if (name.startswith(("honortitle_", "headframe_"))
                        or (name.startswith(("head_", "playerhead_")) and name.endswith(("_xxl", "_xl")))):
                    yield name, sprite_image(obj.read())


def pixel_hash(image):
    # Ignore colors of transparent pixels. Game textures bleed RGB into transparent
    # margins to avoid seams, whereas prior PNG exports cleared these margins.
    digest = hashlib.sha256(str(image.size).encode("ascii"))
    digest.update(image.convert("RGBA").convert("RGBa").tobytes())
    return digest.hexdigest()


def store_image(image, directory, cache):
    image = image.convert("RGBA")
    image.paste((0, 0, 0, 0), mask=image.getchannel("A").point([255] + [0] * 255))
    raw = hashlib.sha256(str(image.size).encode("ascii") + image.tobytes()).hexdigest()
    if raw not in cache:
        if not image.getbbox():
            raise ValueError("empty image")
        stream = BytesIO()
        image.save(stream, "PNG")
        png = stream.getvalue()
        digest = hashlib.sha256(png).hexdigest()
        path = f"images/{digest[:24]}.png"
        target = directory / path
        if not target.is_file() or target.read_bytes() != png:
            write_bytes(target, png)
        cache[raw] = dict(path=path, sha256=digest, pixels=pixel_hash(image), size=list(image.size))
    return cache[raw]


def referenced_images(data):
    icons = {v for k in ("avatars", "cards", "frames") for v in data[k].values()}
    for title in data["titles"].values():
        for variant in [title, *title.get("levels", [])]:
            icons.update((variant["long"], variant["short"]))
    return frozenset(icons)


def extract_images(sources, directory, bundle_cache, pixel_cache, requested):
    art = {}
    # Regional overrides come after the common bundles, including paths without _lang.
    for name, source in sources.items():
        if name == TABLE:
            continue
        cache_key = source.sha256, requested
        if cache_key not in bundle_cache:
            images = {}
            for key, image in sprites(source):
                if key in images:
                    raise ValueError(f"{name}: ambiguous sprite {key}")
                if key in requested or key.startswith("zs_honor_level_"):
                    images[key] = store_image(image, directory, pixel_cache)
                elif key.startswith("honortitle_"):
                    # Unreferenced art in a client does not imply a usable in-game title.
                    images[key] = dict(pixels=pixel_hash(image), size=list(image.size))
            bundle_cache[cache_key] = images
            gc.collect()
        for key, info in bundle_cache[cache_key].items():
            art[key] = dict(info, bundle=name)
    return art


def link_images(data, art):
    missing = set()

    def link(mapping, key):
        asset = mapping[key]
        if asset not in art:
            missing.add(asset)
            del mapping[key]
        else:
            mapping[key] = art[asset]["path"]

    data["stars"] = {k.rsplit("_", 1)[1]: v["path"] for k, v in art.items() if k.startswith("zs_honor_level_")}
    for kind in ("avatars", "cards", "frames"):
        for key in list(data[kind]):
            link(data[kind], key)
    aliases = {}
    for title in data["titles"].values():
        for variant in [title, *title.get("levels", [])]:
            for star in variant.get("starIcons", []):
                if str(star) not in data["stars"]:
                    missing.add(f"zs_honor_level_{star}")
            match = re.fullmatch(r"honortitle_affinity_(\d+)_s(\d*)", variant["short"])
            for key in ("long", "short"):
                link(variant, key)
            if match:
                key = f"affinity_{match[1]}_{match[2] or '1'}"
                aliases[key] = {k: variant[k] for k in ("long", "short") if k in variant}
    data["titles"].update(aliases)
    return sorted(missing)


def compare_titles(art, prior, directory):
    now = {name: img["pixels"] for name, img in art.items() if name.startswith("honortitle_")}
    changed = {}
    for key in sorted(now.keys() & prior.keys()):
        path, pixels = prior[key]
        if pixels == now[key]:
            continue
        delta = None
        if "path" in art[key]:
            with Image.open(path) as before, Image.open(directory / art[key]["path"]) as after:
                if before.size == after.size:
                    diff = ImageChops.difference(before.convert("RGBA").convert("RGBa"), after.convert("RGBa"))
                    delta = max(hi for _, hi in diff.getextrema())
        changed[key] = delta
    return dict(current=len(now), previous=len(prior), added=sorted(now.keys() - prior.keys()),
                removed=sorted(prior.keys() - now.keys()),
                unreferenced=sorted(key for key in now if "path" not in art[key]), changed=changed)


def legacy_titles(path):
    if path is None:
        return {}
    baseline = {}
    for source in path.glob("honortitle_*.png"):
        with Image.open(source) as image:
            baseline[source.stem.lower()] = source, pixel_hash(image)
    if not baseline:
        raise ValueError(f"{path}: no old titles found")
    return baseline


def output_paths(root):
    public = root / "public/profiles/v1"
    private = root / "originals/profiles"
    for directory in (public, public / "images", private):
        if not directory.resolve().is_relative_to(root.resolve()) or _game_install_ancestor(directory.resolve()):
            raise ValueError(f"unsafe output directory: {directory}")
    return public, private


def encode(data):
    return (json.dumps(data, ensure_ascii=False, separators=(",", ":")) + "\n").encode("utf-8")


def export(games, root, prior):
    public, private = output_paths(root)
    bundle_cache, pixel_cache, indexes = {}, {}, {}
    for region, (versions, sources) in checked_inputs(games).items():
        data = catalog(region, Archive(sources[TABLE].file))
        data.update(versions)
        art = extract_images(sources, public, bundle_cache, pixel_cache, referenced_images(data))
        count = len(data["titles"])
        missing = link_images(data, art)
        changes = compare_titles(art, prior, public)
        report = dict(region=region, **versions, titles=count, missing=missing, differences=changes,
                      sources={k: dict(region=v.region, sha256=v.sha256) for k, v in sources.items()}, images=art)
        write_bytes(private / f"{region}-{versions['resourceVersion']}.json", encode(report))
        print(region, versions, "titles", count, "sprites", changes["current"], "added", len(changes["added"]),
              "changed", len(changes["changed"]), "removed", len(changes["removed"]), "missing", missing, flush=True)
        if not count or missing or not data["cards"] or not data["avatars"]:
            raise ValueError(f"{region}: incomplete export, previous indexes preserved")
        indexes[region] = encode(data)
    for region, contents in indexes.items():
        write_bytes(public / f"{region}.json", contents)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for region in LANGUAGES:
        parser.add_argument(f"--{region}-game", dest=region, type=Path)
    parser.add_argument("--old-titles", type=Path, help="optional directory containing previous honortitle_*.png files")
    parser.add_argument("--out", required=True, type=Path, help="staging root with public and originals subdirectories")
    args = parser.parse_args()
    games = {region: path for region in LANGUAGES if (path := getattr(args, region)) is not None}
    if not games:
        parser.error("provide at least one --REGION-game directory")
    export(games, args.out, legacy_titles(args.old_titles))


if __name__ == "__main__":
    main()
