import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from PIL import Image

import profiles
from arcx import decode_row


class ProfileTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)

    def test_rebuild_canvas_from_bottom_left_without_double_alpha(self):
        sprite = Image.new("RGBA", (3, 2), (2, 4, 8, 127))
        image = profiles.restore_canvas(sprite, (8, 7), (2.02, 1.04))
        self.assertEqual(image.getbbox(), (2, 4, 5, 6))
        self.assertEqual(image.getpixel((2, 4)), (2, 4, 8, 127))
        with self.assertRaises(ValueError):
            profiles.restore_canvas(sprite, (3, 2), (2, 0))

    def test_transparent_rgb_is_not_a_new_title(self):
        old = Image.new("RGBA", (4, 4))
        old.putpixel((1, 1), (255, 0, 0, 255))
        new = old.copy()
        new.putpixel((0, 0), (99, 99, 99, 0))
        cache = {}
        self.assertEqual(profiles.store_image(old, self.root, cache), profiles.store_image(new, self.root, cache))
        self.assertEqual(len(cache), 1)
        old.save(self.root / "honortitle_old.png")
        old.save(self.root / "honortitle_gone.png")
        prior = profiles.legacy_titles(self.root)
        art = {"honortitle_old": profiles.store_image(new, self.root, cache), "honortitle_new": {"pixels": "a"}}
        result = profiles.compare_titles(art, prior, self.root)
        self.assertEqual(result["changed"], {})
        self.assertEqual(result["added"], ["honortitle_new"])
        self.assertEqual(result["removed"], ["honortitle_gone"])
        self.assertEqual(result["unreferenced"], ["honortitle_new"])
        new.putpixel((1, 1), (255, 23, 0, 255))
        art["honortitle_old"] = profiles.store_image(new, self.root, cache)
        self.assertEqual(profiles.compare_titles(art, prior, self.root)["changed"], {"honortitle_old": 23})

    def test_repeated_fields_preserve_star_order_without_changing_single_value_reads(self):
        record = bytes([48, 2, 48, 1, 48, 1])
        self.assertEqual(decode_row(record, {6: "stars"}, ("stars",)), {"stars": [2, 1, 1]})
        self.assertEqual(decode_row(record, {6: "stars"}), {"stars": 1})

    def test_affinity_thresholds_and_dorm(self):
        tables = {
            "Honor": [dict(id=112166, type=2, name="holiday", long="Main", short="Short"),
                      dict(id=140001, type=5, name="dorm", long="Dorm_L", short="Dorm_S")],
            "HonorCharacter": [dict(id=11216600 + n, level=n, stars=[2, 1],
                                    long="Main" if n < 21 else "HonorTitle_Affinity_166_L2_lang",
                                    short="Short" if n < 21 else "HonorTitle_Affinity_166_S2") for n in (21, 10, 11)],
            "HonorLevel": [],
            "DormHonorTitle": [dict(level=1, long="Dorm_L", short="Dorm_S")],
        }
        with patch.object(profiles, "read_table", side_effect=lambda _, table, **kwargs: tables[table]):
            titles = profiles.title_rows(None, {"holiday": "小小的许愿星"})
        self.assertEqual([entry["level"] for entry in titles[112166]["levels"]], [10, 21])
        self.assertEqual(titles[140001]["levels"][0]["starIcons"], [])
        self.assertEqual(titles[112166]["levels"][0]["starIcons"], [2, 0])
        data = dict(titles=titles, avatars={}, frames={}, cards={})
        images = {key: {"path": key + ".png"} for key in profiles.referenced_images(data)}
        images.update({"zs_honor_level_0": {"path": "grey.png"}, "zs_honor_level_2": {"path": "green.png"}})
        self.assertEqual(profiles.link_images(data, images), [])
        self.assertEqual(data["titles"]["affinity_166_2"]["long"], "honortitle_affinity_166_l2_lang.png")
        self.assertEqual(titles[112166]["name"], "小小的许愿星")

    def test_regional_override_wins_unreferenced_art_not_published(self):
        files = {name: profiles.Source("jp", self.root / name, name) for name in ("base", "jp")}

        def sprites(source):
            yield "honortitle_a", Image.new("RGBA", (1, 1), "green" if source.file.name == "jp" else "red")
            yield "honortitle_unused", Image.new("RGBA", (1, 1), "yellow")

        with patch.object(profiles, "sprites", side_effect=sprites):
            result = profiles.extract_images(files, self.root, {}, {}, frozenset({"honortitle_a"}))
        self.assertNotIn("path", result["honortitle_unused"])
        self.assertEqual(result["honortitle_a"]["bundle"], "jp")
        with Image.open(self.root / result["honortitle_a"]["path"]) as image:
            self.assertEqual(image.getpixel((0, 0)), (0, 128, 0, 255))

    def fake_game(self, region, altered):
        game = self.root / region
        root = game / "Persistent_Store"
        (root / "Tables").mkdir(parents=True)
        (root / "AssetBundles").mkdir()
        rows = ["$RES_VER:1234", "$GAME_VER:2.3.0"]
        for name in ["data.arcx", "ui_commonex.unity3d", *(f"icon-{i:x}.unity3d" for i in range(16))]:
            content = name.encode()
            digest = hashlib.md5(content).hexdigest()
            rows.append(f"{name}|{digest}|{len(content)}|")
            (root / ("Tables" if name == "data.arcx" else "AssetBundles") / name).write_bytes(
                b"altered" if altered and name == "icon-1.unity3d" else content)
        (root / "ss_win.mani").write_text("\n".join(rows))
        return game

    def test_modified_bundle_requires_exact_manifest_match(self):
        game = self.fake_game("bili", True)
        with self.assertRaisesRegex(ValueError, "no verified source"):
            profiles.checked_inputs({"bili": game})
        inputs = profiles.checked_inputs({"bili": game, "cn": self.fake_game("cn", False)})
        self.assertEqual(inputs["bili"][1]["icon-1.unity3d"].region, "cn")
        self.assertEqual(inputs["bili"][1]["icon-2.unity3d"].region, "bili")
        with self.assertRaisesRegex(ValueError, "unsafe output"):
            profiles.output_paths(game / "nested")

    def test_missing_asset_keeps_previous_index(self):
        root = self.root / "export"
        index = root / "public/profiles/v1/cn.json"
        profiles.write_bytes(index, b"previous")
        catalog = dict(titles={1: dict(long="a", short="b")}, avatars={1: "a"}, cards={1: "c"}, frames={})
        with (patch.object(profiles, "catalog", return_value=catalog),
              patch.object(profiles, "Archive"), patch.object(profiles, "extract_images", return_value={}),
              self.assertRaisesRegex(ValueError, "previous indexes preserved")):
            profiles.export({"cn": self.fake_game("cn", False)}, root, {})
        self.assertEqual(index.read_bytes(), b"previous")
        report = json.loads((root / "originals/profiles/cn-1234.json").read_bytes())
        self.assertEqual(report["missing"], ["a", "b", "c"])


if __name__ == "__main__":
    unittest.main()
