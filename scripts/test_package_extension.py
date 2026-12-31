import json
import pathlib
import shutil
import tempfile
import unittest
import zipfile

import scripts.package_extension as pkg

ROOT = pathlib.Path(__file__).resolve().parent.parent
EXT_DIR = ROOT / "extensions" / "chrome-companion"


class PackageExtensionTests(unittest.TestCase):
    def test_derives_expected_extension_id(self) -> None:
        manifest = json.loads((EXT_DIR / "manifest.json").read_text(encoding="utf-8"))
        self.assertEqual(pkg.derive_extension_id(manifest["key"]), pkg.EXPECTED_EXTENSION_ID)

    def test_builds_deterministic_cws_and_unpacked_zips(self) -> None:
        with tempfile.TemporaryDirectory() as tmp1, tempfile.TemporaryDirectory() as tmp2:
            r1 = pkg.package_extension(EXT_DIR, pathlib.Path(tmp1))
            r2 = pkg.package_extension(EXT_DIR, pathlib.Path(tmp2))
            self.assertEqual(r1["cws"][1], r2["cws"][1])
            self.assertEqual(r1["unpacked"][1], r2["unpacked"][1])

            with zipfile.ZipFile(r1["cws"][0]) as zc:
                self.assertEqual(sorted(zc.namelist()), sorted(pkg.ALLOWLISTED_FILES))
                cws_manifest = json.loads(zc.read("manifest.json").decode("utf-8"))
                self.assertNotIn("key", cws_manifest)
                self.assertEqual(cws_manifest["permissions"], pkg.EXPECTED_PERMISSIONS)

            with zipfile.ZipFile(r1["unpacked"][0]) as zu:
                self.assertEqual(sorted(zu.namelist()), sorted(pkg.ALLOWLISTED_FILES))
                unpacked_manifest = json.loads(zu.read("manifest.json").decode("utf-8"))
                self.assertIn("key", unpacked_manifest)
                self.assertEqual(pkg.derive_extension_id(unpacked_manifest["key"]), pkg.EXPECTED_EXTENSION_ID)

    def test_rejects_bad_permissions_and_wrong_key(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            copy_dir = pathlib.Path(tmp) / "ext"
            shutil.copytree(EXT_DIR, copy_dir)
            m_path = copy_dir / "manifest.json"
            orig = json.loads(m_path.read_text(encoding="utf-8"))

            bad_perm = dict(orig, permissions=orig["permissions"] + ["cookies"])
            m_path.write_text(json.dumps(bad_perm), encoding="utf-8")
            with self.assertRaises(ValueError):
                pkg.validate_extension_dir(copy_dir)

            bad_key = dict(orig, key="AAAA")
            m_path.write_text(json.dumps(bad_key), encoding="utf-8")
            with self.assertRaises(ValueError):
                pkg.validate_extension_dir(copy_dir)

    def test_detach_clears_opener_tracking(self) -> None:
        bg = (EXT_DIR / "background.js").read_text(encoding="utf-8")
        detach_idx = bg.index("async function detachTab(")
        detach_all_idx = bg.index("async function detachAllTabs(")
        self.assertIn("openerByTabId.delete(tabId)", bg[detach_idx:detach_all_idx])
        self.assertIn("openerByTabId.clear()", bg[detach_all_idx : detach_all_idx + 400])

    def test_v030_screencast_and_reload_guards(self) -> None:
        manifest = json.loads((EXT_DIR / "manifest.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["version"], "0.3.0")
        bg = (EXT_DIR / "background.js").read_text(encoding="utf-8")
        self.assertIn("case 'start_screencast':", bg)
        self.assertIn("if (!attachedTabIds.has(tabId))", bg[bg.index("case 'start_screencast':") : bg.index("case 'stop_screencast':")])
        self.assertIn("Page.screencastFrameAck", bg)
        self.assertIn("case 'reload_extension':", bg)
        self.assertIn("chrome.runtime.reload()", bg)

    def test_page_navigate_restricted_tab_fallback(self) -> None:
        bg = (EXT_DIR / "background.js").read_text(encoding="utf-8")
        fn_start = bg.index("async function navigateRestrictedTabViaUpdate(")
        fn_end = bg.index("async function detachTab(")
        fn_body = bg[fn_start:fn_end]
        domain_idx = fn_body.index("isDomainAllowed(targetUrl)")
        update_idx = fn_body.index("chrome.tabs.update(")
        self.assertLess(domain_idx, update_idx, "Domain Guard must run before chrome.tabs.update")
        cdp_start = bg.index("case 'cdp':")
        cdp_head = bg[cdp_start : cdp_start + 1500]
        self.assertIn("navigateRestrictedTabViaUpdate(", cdp_head)
        self.assertIn("Cannot access|chrome-extension:\\/\\/|chrome:\\/\\/", cdp_head)


if __name__ == "__main__":
    unittest.main()
