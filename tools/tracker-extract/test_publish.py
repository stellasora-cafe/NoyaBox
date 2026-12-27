import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import extract


class PublishTests(unittest.TestCase):
    def setUp(self):
        temporary = TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.game = self.root / "game-cn"
        self.jp = self.root / "game-jp/Persistent_Store/Tables/data.arcx"
        self.publish = self.root / "publish"

    def arguments(self, publish):
        return ["extract.py", "--cn-game", str(self.game), "--jp-arcx", str(self.jp),
                "--out-data", str(self.root / "data"), "--out-assets", str(self.root / "assets"),
                "--publish-dir", str(publish)]

    def test_publish_tree(self):
        items = [{"id": 123, "name": "Traveler", "kind": "traveler"},
                 {"id": 214001, "name": "Disc", "kind": "disc"}]
        banners = [{"gid": 1, "name": "Banner"}]
        portraits = {Path(folder, "1.png"): b"sample" for folder in ("travelers", "discs", "emblems", "rewards")}
        with (patch.object(sys, "argv", self.arguments(self.publish)),
              patch.object(extract, "Archive"), patch.object(extract, "extract_data", return_value=(items, banners)),
              patch.object(extract, "extract_portraits", return_value=portraits)):
            extract.main()
        for server in extract.LANGUAGES:
            for name in ("catalog.json", "banners.json"):
                path = Path(server, name)
                payload = (self.publish / path).read_bytes()
                self.assertEqual(payload, (self.root / "data" / path).read_bytes())
                self.assertEqual(json.loads(payload)["server"], server)
        for path, content in portraits.items():
            self.assertEqual((self.publish / "assets" / path).read_bytes(), content)

    def test_publish_inside_either_game_is_rejected_before_extraction(self):
        for output in (self.game / "publish", self.jp.parents[2] / "publish"):
            with (self.subTest(output=output), patch.object(sys, "argv", self.arguments(output)),
                  patch.object(extract, "Archive") as archive, self.assertRaises(SystemExit) as stopped):
                extract.main()
            self.assertEqual(stopped.exception.code, 1)
            archive.assert_not_called()
            self.assertFalse(output.exists())

    def test_publish_inside_separate_game_install_is_rejected_when_reading_backup(self):
        backup_jp = self.root / "backups/261114/data.arcx"
        real_jp = self.root / "StellaSora_JP"
        (real_jp / "Persistent_Store/Tables").mkdir(parents=True)
        (real_jp / "Persistent_Store/Tables/data.arcx").write_bytes(b"stub")
        argv = ["extract.py", "--cn-game", str(self.game), "--jp-arcx", str(backup_jp),
                "--out-data", str(self.root / "data"), "--out-assets", str(self.root / "assets"),
                "--publish-dir", str(real_jp / "publish")]
        with (patch.object(sys, "argv", argv), patch.object(extract, "Archive") as archive,
              self.assertRaises(SystemExit) as stopped):
            extract.main()
        self.assertEqual(stopped.exception.code, 1)
        archive.assert_not_called()
        self.assertFalse((real_jp / "publish").exists())

    def test_publish_failure_preserves_existing_publish_directory(self):
        (self.publish / "cn").mkdir(parents=True)
        (self.publish / "cn/catalog.json").write_text('{"old":true}', encoding="utf-8")
        items = [{"id": 123, "name": "Traveler", "kind": "traveler"},
                 {"id": 214001, "name": "Disc", "kind": "disc"}]
        banners = [{"gid": 1, "name": "Banner"}]
        real_write_json = extract.write_json
        def fail_on_publish_banners(path, payload):
            if ".stage-" in str(path) and path.name == "banners.json":
                raise OSError("disk full")
            return real_write_json(path, payload)
        with (patch.object(sys, "argv", self.arguments(self.publish)),
              patch.object(extract, "Archive"), patch.object(extract, "extract_data", return_value=(items, banners)),
              patch.object(extract, "extract_portraits", return_value={}),
              patch.object(extract, "write_json", side_effect=fail_on_publish_banners),
              self.assertRaises(SystemExit) as stopped):
            extract.main()
        self.assertEqual(stopped.exception.code, 1)
        self.assertEqual((self.publish / "cn/catalog.json").read_text(encoding="utf-8"), '{"old":true}')
        self.assertEqual([p.name for p in self.publish.parent.glob("*.stage-*")], [])
