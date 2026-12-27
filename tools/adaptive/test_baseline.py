"""Tiny offline snapshots for reviewed major releases and the legacy builder."""
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest

from assemble import inspect
from seal import catalog_name, check_baseline


def digest(data):
    return hashlib.sha256(data).hexdigest()


class BaselineTest(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.args = SimpleNamespace(**{k: root/k for k in ("baseline", "first", "second", "snapshot", "specs", "out")})
        self.args.out.mkdir()
        self.args.specs.mkdir()

    def fixture(self, tag="JP", diff=0, legacy=False):
        game, client = ("2.3.0", "2.0.0") if legacy else ("3.1.0", "3.0.0")
        args = self.args
        home = args.baseline/("StellaSora_"+tag)
        target = "Persistent_Store/AssetBundles/example.unity3d"
        for directory, data in ((home, b"original"), (args.first/tag, b"edited"), (args.second/tag, b"edited")):
            (directory/target).parent.mkdir(parents=True, exist_ok=True)
            (directory/target).write_bytes(data)
        index = json.dumps([dict(path=target, layer="disc" if tag == "CN" else "ui_art_persistent",
                                 original_sha256=digest(b"original"), mode="art")]).encode()
        (args.specs/f"index-{tag}.json").write_bytes(index)
        raw = (f"$GAME_VER:{game}\n$CLIENT_VER:{client}\n$CLIENT_VER_COMP_MODE:TARGET\n$RES_VER:888\n").encode()
        (home/"Persistent_Store/ss_win.mani").write_bytes(raw)
        snapshot = args.snapshot/tag
        snapshot.mkdir(parents=True)
        name = f"p_{diff}_m.ss_win.mani" if diff else "ss_win.mani"
        (snapshot/name).write_bytes(raw)
        obs = dict(maintenance=True, region=tag, revision=100, diff=diff, res_ver="888", sha256={name: digest(raw)})
        if not legacy:
            obs.update(game_version=game, client=client)
        (snapshot/"observation.json").write_text(json.dumps(obs), encoding="utf8")
        return {tag: dict(game_version=game, client=client, revision=100, diff_no=diff,
                          res_ver="888", catalog_sha256=digest(raw), index_sha256=digest(index))}

    def test_reviewed_full_and_diff(self):
        review = {**self.fixture("JP"), **self.fixture("CN", 2)}
        for region, diff in (("JP", 0), ("CN", 2)):
            target = inspect(region, self.args, review)
            self.assertEqual((target.region, target.game, target.client, target.diff), (region, "3.1.0", "3.0.0", diff))
            self.assertEqual(target.catalog_sha256, review[region]["catalog_sha256"])

    def test_legacy_build(self):
        self.fixture(diff=15, legacy=True)
        self.assertEqual(inspect("JP", self.args).game, "2.3.0")

    def test_live_baseline_requires_matching_review(self):
        review = self.fixture("CN", 2)
        path = self.args.snapshot/"CN/observation.json"
        live = dict(json.loads(path.read_bytes()), maintenance=False)
        path.write_text(json.dumps(live), encoding="utf8")
        with self.assertRaisesRegex(ValueError, "reviewed"):
            inspect("CN", self.args, review)
        review["CN"]["maintenance"] = False
        target = inspect("CN", self.args, review)
        self.assertIs(target.maintenance, False)
        plan = dict(review["CN"], region="CN")
        check_baseline(live, plan, maintenance=target.maintenance)
        with self.assertRaisesRegex(ValueError, "baseline changed"):
            check_baseline(dict(live, maintenance=True), plan, maintenance=target.maintenance)
        with self.assertRaisesRegex(ValueError, "baseline changed"):
            check_baseline(live, plan)
        review["CN"]["maintenance"] = 0
        with self.assertRaisesRegex(ValueError, "reviewed"):
            inspect("CN", self.args, review)

    def test_prohibit_unreviewed_inputs(self):
        review = self.fixture()
        with self.assertRaisesRegex(ValueError, "--review"):
            inspect("JP", self.args)
        for key, value in dict(game_version="2.3.0", client="2.0.0", res_ver="777", revision=101,
                               diff_no=False, catalog_sha256="a"*64, index_sha256="b"*64).items():
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, "reviewed"):
                inspect("JP", self.args, {"JP": {**review["JP"], key: value}})
        with self.assertRaisesRegex(ValueError, "reviewed"):
            inspect("JP", self.args, {"CN": review["JP"]})
        (self.args.specs/"index-JP.json").write_bytes(b"[]")
        with self.assertRaisesRegex(ValueError, "reviewed"):
            inspect("JP", self.args, review)

    def test_catalog_and_double_build(self):
        review = self.fixture("CN")
        (self.args.second/"CN/Persistent_Store/AssetBundles/example.unity3d").write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "non-deterministic"):
            inspect("CN", self.args, review)
        (self.args.snapshot/"CN/ss_win.mani").write_bytes(b"wrong catalog")
        with self.assertRaisesRegex(ValueError, "official catalog"):
            inspect("CN", self.args, review)

    def test_invalid_diff(self):
        for diff in (None, False, "0", -1, 100001):
            with self.subTest(diff=diff), self.assertRaises(ValueError):
                catalog_name(diff)


if __name__ == "__main__":
    unittest.main()
