from pathlib import Path
import unittest
from unittest.mock import patch

import extract


def read_fields(tables, table, **fields):
    return [{key: row[i] for key, i in fields.items() if i in row} for row in tables.get(table, [])]


@patch.object(extract, "read_table", read_fields)
class GachaLayoutTest(unittest.TestCase):
    def setUp(self):
        self.tables = {
            "Character": [{1: i, 2: str(i), 3: True, 4: True, 5: 1} for i in (166, 158)],
            "Item": [{1: 166, 2: "166"}, {1: 158, 2: "158"}, {1: 86023, 2: "box", 19: "Icon/Item/Box"}],
            "GachaPkg": [{1: 11, 2: 166, 3: 10}, {1: 13, 2: 158, 3: 1}],
        }
        self.texts = {
            "Character": {"166": "主推", "158": "副推"},
            "Item": {"166": "主推", "158": "副推", "box": "自选包"},
            "Gacha": {"name": "限定招募"},
            "GachaType": {"GachaType.8.1": "限定"},
        }
        self.banner = {1: 10166, 2: "name", 3: 1, 4: 8, 11: 11}

    def extract_banner(self, fields):
        self.tables["Gacha"] = [self.banner | fields]
        with patch.object(extract, "localized_tables", return_value=self.texts):
            _, banners = extract.extract_data(self.tables, "cn")
        return banners[0]

    def test_legacy_four_star_package_is_not_secondary_up(self):
        banner = self.extract_banner({
            12: 12, 16: 166, 19: "2026-12-04T12:00:00+08:00", 20: "2026-12-22T10:59:59+08:00",
            22: "Icon/Gacha/tab_gacha_1", 25: "db_gacha_tips",
        })
        self.assertEqual((banner["start"], banner["end"], banner["up"]), ("2026-12-04", "2026-12-22", "主推"))
        self.assertNotIn("secondary_up", banner)
        self.assertNotIn("choice_reward", banner)

    def test_secondary_up_and_selection_reward(self):
        banner = self.extract_banner({
            12: 13, 16: 120, 17: 86023, 19: '{"166":1,"158":1}', 20: 3,
            22: "2026-12-22T12:00:00+08:00", 23: "2027-01-12T10:59:59+08:00", 25: "Icon/Gacha/tab_gacha_2",
        })
        self.assertEqual((banner["start"], banner["end"]), ("2026-12-22", "2027-01-12"))
        self.assertEqual((banner["up"], banner["secondary_up"]), ("主推", "副推"))
        self.assertEqual(banner["choice_reward"], {"id": 86023, "name": "自选包"})
        targets = extract.portrait_sources(self.tables, [], [banner])
        self.assertEqual(targets[Path("rewards/86023.png")], ("assets/assetbundles/icon/item/box.png", None))

    def test_unknown_layout_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "unsupported Gacha"):
            self.extract_banner({20: 3, 25: 42})
