"""Build tracker data and portraits from local Stella Sora game archives."""

import argparse
from datetime import datetime, timedelta, timezone
from io import BytesIO
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import struct
from tempfile import NamedTemporaryFile
import uuid

from arcx import Archive, read_table

ROOT = Path(__file__).resolve().parents[2]
LANGUAGES = {
    "cn": ("cn", ("zh_CN",)),
    "jp": ("jp", ("ja_JP",)),
    "intl": ("en", ("en_US", "en_GB", "en")),
    "tw": ("tw", ("zh_TW", "zh_Hant", "zh_HK")),
}
TEXT_TABLES = ("Character", "Item", "Gacha", "GachaType")
RARITY = {1: 5, 2: 4, 3: 3}
PERMANENT_STORAGE = (2, 4)
STARTER_TRAVELER = 125
PERMANENT_LABEL = re.compile(r"常驻|permanent", re.IGNORECASE)
STANDARD_LABEL = re.compile(r"常驻|常駐|常設|permanent", re.IGNORECASE)
STANDARD_WORDS = {"常驻": "常规", "常駐": "常規", "常設": "通常", "permanent": "Standard"}


def localized_tables(archive, server):
    _, locales = LANGUAGES[server]
    for locale in locales:
        paths = {table: f"language/{locale}/{table}.json" for table in TEXT_TABLES}
        if all(path in archive for path in paths.values()):
            return {table: json.loads(archive.member(path)) for table, path in paths.items()}
    raise ValueError(f"{archive.path}: missing complete {server} language tables ({', '.join(locales)})")


def localized_name(labels, key):
    name = labels.get(key)
    if not isinstance(name, str) or not name.strip():
        raise ValueError(f"missing localized text for {key!r}")
    return name


def banner_type(label, storage_id, gid):
    # Some limited banners feature standard-pool items. Keep the label distinct
    # from the permanent banner types recognized by tracker consumers.
    if storage_id in PERMANENT_STORAGE:
        return label if PERMANENT_LABEL.search(label) else f"{label} · Permanent"
    label = STANDARD_LABEL.sub(lambda match: STANDARD_WORDS[match[0].casefold()], label)
    if (storage_id == 6 or gid == 1001) and "anniversary" not in label.casefold():
        return f"{label} · Anniversary"
    return label


def gacha_rows(archive):
    # 2.3 added a second featured package and selection fields without
    # changing the table version. The tab icon follows the dates and sort key
    # in both layouts, including rows without a start/end date.
    tabs = read_table(archive, "Gacha", legacy_icon=22, icon=25)
    if tabs and all(str(row.get("icon", "")).startswith("Icon/Gacha/") for row in tabs):
        fields = dict(secondary_package=12, guaranteed=17, choices=19, start=22, end=23)
    elif tabs and all(str(row.get("legacy_icon", "")).startswith("Icon/Gacha/") for row in tabs):
        # Field 12 used to identify the four-star pool.
        fields = dict(guaranteed=16, start=19, end=20)
    else:
        raise ValueError("unsupported Gacha table layout")
    return read_table(archive, "Gacha", id=1, name=2, storage=3, type_id=4, up_package=11, **fields)


def featured_item_id(banner, packages, catalog, field="up_package"):
    package_id = banner.get(field)
    if not package_id:
        return None
    candidates = {
        goods_id: weight
        for goods_id, weight in packages[package_id]
        if goods_id in catalog and catalog[goods_id]["five_star"] and weight > 0
    }
    if not candidates:
        return None
    maximum = max(candidates.values())
    best = [goods_id for goods_id, weight in candidates.items() if weight == maximum]
    if len(best) == 1:
        return best[0]
    # The starter pool offers several equal-weight travelers. Tracker's
    # single-name field has historically displayed Freesia for that pool.
    if banner["id"] == 5 and STARTER_TRAVELER in best:
        return STARTER_TRAVELER
    guaranteed = banner.get("guaranteed")
    return guaranteed if guaranteed in best else None


def extract_data(archive, server):
    texts = localized_tables(archive, server)
    travelers = read_table(archive, "Character", id=1, name=2, visible=3, available=4, grade=5)
    discs = read_table(archive, "Disc", id=1, visible=4, available=5)
    items = read_table(archive, "Item", id=1, title=2, rarity=7)
    item_by_id = {item["id"]: item for item in items}
    catalog = {}
    for traveler in travelers:
        if traveler.get("visible") and traveler.get("available"):
            item_id = traveler["id"]
            rarity = RARITY[traveler["grade"]]
            catalog[item_id] = {
                "id": item_id,
                "kind": "traveler",
                "name": localized_name(texts["Character"], traveler["name"]),
                "rarity": rarity,
                "five_star": rarity == 5,
            }
    for disc in discs:
        if disc.get("visible") and disc.get("available"):
            item_id = disc["id"]
            item = item_by_id[item_id]
            rarity = RARITY[item["rarity"]]
            catalog[item_id] = {
                "id": item_id,
                "kind": "disc",
                "name": localized_name(texts["Item"], item["title"]),
                "rarity": rarity,
                "five_star": rarity == 5,
            }

    packages = {}
    for row in read_table(archive, "GachaPkg", package=1, goods=2, weight=3):
        packages.setdefault(row["package"], []).append((row["goods"], row.get("weight", 0)))
    banners = []
    for banner in gacha_rows(archive):
        gid = banner["id"]
        storage = banner["storage"]
        permanent = storage in PERMANENT_STORAGE
        label = localized_name(texts["GachaType"], f"GachaType.{banner['type_id']}.1")
        featured = None if permanent else featured_item_id(banner, packages, catalog)
        entry = {
            "gid": gid,
            "name": localized_name(texts["Gacha"], banner["name"]),
            "start": "" if permanent else banner.get("start", "")[:10],
            "end": "" if permanent else banner.get("end", "")[:10],
            "up": "" if featured is None else localized_name(texts["Item"], item_by_id[featured]["title"]),
            "type": banner_type(label, storage, gid),
        }
        if banner.get("secondary_package"):
            secondary = featured_item_id(banner, packages, catalog, "secondary_package")
            if secondary is None or secondary == featured:
                raise ValueError(f"{server}: no distinct secondary UP for banner {gid}")
            entry["secondary_up"] = catalog[secondary]["name"]
        if banner.get("choices"):
            reward = banner["guaranteed"]
            entry["choice_reward"] = {"id": reward, "name": localized_name(texts["Item"], item_by_id[reward]["title"])}
        banners.append(entry)
    return [catalog[item_id] for item_id in sorted(catalog)], sorted(banners, key=lambda banner: banner["gid"])


def icon_asset(path, suffix=""):
    path = PurePosixPath(path.lower())
    return f"assets/assetbundles/{path.parent}/{path.stem}{suffix}.png"


def portrait_sources(archive, catalog, banners):
    targets = {}
    characters = {row["id"]: row for row in read_table(archive, "Character", id=1, skin=6)}
    skins = {row["id"]: row for row in read_table(archive, "CharacterSkin", id=1, icon=18)}
    items = {row["id"]: row for row in read_table(archive, "Item", id=1, icon=19)}
    for entry in catalog:
        item_id = entry["id"]
        if entry["kind"] == "traveler":
            skin = skins[characters[item_id]["skin"]]
            targets[Path("travelers", f"{item_id}.png")] = (icon_asset(skin["icon"], "_xl"), None)
        elif entry["five_star"]:
            targets[Path("discs", f"{item_id}.png")] = (icon_asset(items[item_id]["icon"], "_b"), None)
    for banner in banners:
        if reward := banner.get("choice_reward"):
            item_id = reward["id"]
            targets[Path("rewards", f"{item_id}.png")] = (icon_asset(items[item_id]["icon"]), None)

    equip_root = Path("xtlr_Data", "StreamingAssets", "InstallResource")
    for row in read_table(archive, "CharGem", id=1, icon=5):
        # CharGem IDs identify tracker slots. The resource code in Icon gives
        # the actual art family and variant, e.g. ID 102 uses resource 201.
        resource = PurePosixPath(row["icon"]).name
        match = re.fullmatch(r"([123])(0[123])", resource)
        if not match:
            raise ValueError(f"unsupported CharGem icon {row['icon']!r} for ID {row['id']}")
        family, variant = match.groups()
        name = f"chargem_{'abc'[int(family) - 1]}_{variant}"
        icon = icon_asset(f"Icon/Equipment/{name}")
        fallback = equip_root / f"equip_{resource}.unity3d"
        targets[Path("emblems", f"{row['id']}.png")] = (icon, (fallback, icon_asset(f"Equipment/{resource}/{name}")))
    return targets


def optimize_portrait(image):
    from PIL import Image

    portrait = image.convert("RGBA")
    portrait.thumbnail((160, 160), Image.Resampling.LANCZOS)
    lossless = BytesIO()
    portrait.save(lossless, format="PNG", optimize=True)
    if lossless.tell() > 25 * 1024:
        palette = portrait.quantize(colors=256, method=Image.Quantize.FASTOCTREE)
        indexed = BytesIO()
        palette.save(indexed, format="PNG", optimize=True)
        if indexed.tell() < lossless.tell():
            return indexed.getvalue()
    return lossless.getvalue()


def extract_portraits(game, archive, catalog, banners):
    import UnityPy

    def load_textures(bundle, expected):
        with bundle.open("rb") as stream:
            env = UnityPy.load(stream, path=str(bundle.parent))
            for path, obj in env.container.items():
                path = path.lower()
                if path in expected and obj.type.name == "Texture2D":
                    yield path, optimize_portrait(obj.read().image)

    targets = portrait_sources(archive, catalog, banners)
    bundles = sorted(game.glob("Persistent_Store/AssetBundles/icon-*.unity3d"))
    if not bundles:
        raise ValueError(f"{game}: no icon bundles found in Persistent_Store/AssetBundles")
    expected = {icon for icon, _ in targets.values()}
    textures = {}
    for bundle in bundles:
        textures.update(load_textures(bundle, expected - textures.keys()))
        if textures.keys() == expected:
            break

    portraits = {}
    missing = []
    for output, (icon, fallback) in targets.items():
        data = textures.get(icon)
        if data is None and fallback is not None:
            bundle, asset = fallback
            if (game / bundle).is_file():
                data = dict(load_textures(game / bundle, {asset})).get(asset)
        if data is None:
            missing.append(f"{output.as_posix()} ({icon})")
        else:
            portraits[output] = data
    if missing:
        raise ValueError("missing portrait textures: " + ", ".join(missing))
    return portraits


def write_bytes(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    with NamedTemporaryFile(dir=path.parent, delete=False) as temporary:
        staged = Path(temporary.name)
    try:
        staged.write_bytes(content)
        staged.replace(path)
    finally:
        staged.unlink(missing_ok=True)


def write_json(path, payload):
    write_bytes(path, (json.dumps(payload, ensure_ascii=False, indent=2) + "\n").encode("utf-8"))


def validate_dataset(server, items, banners):
    if not items:
        raise ValueError(f"{server}: catalog has no items")
    if not {"traveler", "disc"}.issubset(item["kind"] for item in items):
        raise ValueError(f"{server}: catalog must contain travelers and discs")
    if not banners:
        raise ValueError(f"{server}: Gacha table produced no banners")

    for label, entries, id_field in (("catalog item", items, "id"), ("banner", banners, "gid")):
        for entry in entries:
            entry_id = entry[id_field]
            if type(entry_id) is not int or entry_id <= 0:
                raise ValueError(f"{server}: {label} has invalid {id_field} {entry_id!r}")
            name = entry["name"]
            if not isinstance(name, str) or not name.strip():
                raise ValueError(f"{server}: {label} {entry_id} has an empty or invalid name")


def _game_install_ancestor(path):
    for candidate in (path, *path.parents):
        if (
            (candidate / "Persistent_Store/Tables/data.arcx").is_file()
            or (candidate / "xtlr.exe").is_file()
            or (candidate / "StellaSora.exe").is_file()
            or (candidate / "xtlr_Data").is_dir()
            or (candidate / "StellaSora_Data").is_dir()
        ):
            return candidate
    return None


def resolve_output_paths(args, inputs):
    protected = {args.cn_game.resolve()}
    for archive in inputs.values():
        if archive is None:
            continue
        resolved = archive.resolve()
        protected.add(resolved.parent)
        for archive_path in (archive, resolved):
            tables = archive_path.parent
            if tables.name.casefold() == "tables" and tables.parent.name.casefold() == "persistent_store":
                protected.add(tables.parent.parent.resolve())

    out_data = args.out_data.resolve()
    out_assets = args.out_assets.resolve()
    publish_dir = args.publish_dir.resolve() if args.publish_dir else None
    data_dirs = [out_data] + ([publish_dir] if publish_dir else [])
    asset_dirs = [out_assets] + ([publish_dir / "assets"] if publish_dir else [])
    for outputs, folders in ((data_dirs, LANGUAGES), (asset_dirs, ("travelers", "discs", "emblems", "rewards"))):
        for output in outputs:
            for target in (output, *(output / folder for folder in folders)):
                resolved_target = target.resolve()
                for root in protected:
                    if resolved_target.is_relative_to(root):
                        raise ValueError(f"{target}: output is inside input game or archive directory {root}")
                game_root = _game_install_ancestor(resolved_target)
                if game_root is not None:
                    raise ValueError(f"{target}: output is inside Stella Sora game installation {game_root}")
    return out_data, out_assets, publish_dir


def write_dataset_files(data_dir, assets_dir, payloads, portraits):
    for server, catalog_obj, banners_obj in payloads:
        write_json(data_dir / server / "catalog.json", catalog_obj)
        write_json(data_dir / server / "banners.json", banners_obj)
    for path, png in sorted(portraits.items()):
        write_bytes(assets_dir / path, png)


def publish_atomic(publish_dir, payloads, portraits):
    publish_dir.parent.mkdir(parents=True, exist_ok=True)
    token = uuid.uuid4().hex
    stage = publish_dir.parent / f".{publish_dir.name}.stage-{token}"
    backup = publish_dir.parent / f".{publish_dir.name}.prev-{token}"
    try:
        stage.mkdir(parents=True, exist_ok=False)
        write_dataset_files(stage, stage / "assets", payloads, portraits)
        had_existing = publish_dir.exists()
        if had_existing:
            publish_dir.rename(backup)
        try:
            stage.rename(publish_dir)
        except OSError:
            if had_existing and backup.exists() and not publish_dir.exists():
                backup.rename(publish_dir)
            raise
        if backup.exists():
            shutil.rmtree(backup)
    finally:
        if stage.exists():
            shutil.rmtree(stage, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cn-game", type=Path, required=True, help="installed CN game directory")
    parser.add_argument("--jp-arcx", type=Path, required=True, help="unpatched JP Tables/data.arcx")
    parser.add_argument("--intl-arcx", type=Path, help="INTL Tables/data.arcx with English text")
    parser.add_argument("--tw-arcx", type=Path, help="TW Tables/data.arcx with Traditional Chinese text")
    parser.add_argument("--out-data", type=Path, default=ROOT / "tracker/data")
    parser.add_argument("--out-assets", type=Path, default=ROOT / "tracker/assets")
    parser.add_argument("--publish-dir", type=Path, help="also write a static tree ready to upload under /tracker/")
    parser.add_argument("--skip-portraits", action="store_true", help="extract JSON only")
    args = parser.parse_args()

    inputs = {
        "cn": args.cn_game / "Persistent_Store/Tables/data.arcx",
        "jp": args.jp_arcx,
        "intl": args.intl_arcx,
        "tw": args.tw_arcx,
    }
    try:
        out_data, out_assets, publish_dir = resolve_output_paths(args, inputs)
        cn_archive = Archive(inputs["cn"])
        datasets = {"cn": extract_data(cn_archive, "cn")}
        for server in ("jp", "intl", "tw"):
            archive_path = inputs[server]
            datasets[server] = extract_data(Archive(archive_path), server) if archive_path else datasets["cn"]
        for server, (items, banners) in datasets.items():
            validate_dataset(server, items, banners)
        portraits = {} if args.skip_portraits else extract_portraits(args.cn_game, cn_archive, *datasets["cn"])

        fetched_at = datetime.now(timezone(timedelta(hours=8))).isoformat(timespec="seconds")
        payloads = []
        for server, (items, banners) in datasets.items():
            metadata = {"version": 1, "server": server, "lang": LANGUAGES[server][0]}
            if inputs[server] is None:
                metadata["fallback_lang"] = "cn"
            payloads.append((
                server,
                {**metadata, "items": items},
                {**metadata, "fetched_at": fetched_at, "banners": banners},
            ))
        write_dataset_files(out_data, out_assets, payloads, portraits)
        if publish_dir is not None:
            publish_atomic(publish_dir, payloads, portraits)
        for server, (items, banners) in datasets.items():
            print(f"{server}: {len(items)} catalog items, {len(banners)} banners")
        if portraits:
            print(f"Portraits: {len(portraits)} PNGs, {sum(map(len, portraits.values())):,} bytes")
    except (OSError, ValueError, KeyError, struct.error, RuntimeError) as error:
        parser.exit(1, f"Extraction failed: {error}\n")


if __name__ == "__main__":
    main()
