"""Unit tests for Markdown release notes generator."""
from pathlib import Path
import subprocess
import tempfile
import unittest

import generate_release_notes as grn


DIGEST_A = "a" * 64
DIGEST_B = "b" * 64
DIGEST_C = "c" * 64


class GenerateReleaseNotesTests(unittest.TestCase):
    def test_renders_prerelease_notes_with_checksums_and_commits(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sums = root / "checksums.txt"
            sums.write_text(
                f"{DIGEST_A.upper()}  modex-0.1.0-dev.92.apk\n"
                f"{DIGEST_B}  *modex_0.1.0-dev.92_linux_amd64.tar.gz\n"
                f"{DIGEST_C}  ./modex-cloud_0.1.0-dev.92_linux_amd64.tar.gz\n",
                encoding="utf-8",
            )
            commits_file = root / "commits.txt"
            commits_file.write_text("- feat(cloud): harden limits (abc123)\nfeat(doctor): add diagnostics (def456)\n", encoding="utf-8")
            out_file = root / "release-notes.md"

            rc = grn.main([
                "--tag", "v0.1.0-dev.92",
                "--checksums", str(sums),
                "--version-code", "148",
                "--commits-file", str(commits_file),
                "--output", str(out_file),
            ])
            self.assertEqual(rc, 0)
            body = out_file.read_text(encoding="utf-8")
            self.assertIn("## Modex v0.1.0-dev.92", body)
            self.assertIn("Pre-release build (`v0.1.0-dev.92`)", body)
            self.assertIn("https://modex.io.vn/install.sh", body)
            self.assertIn("https://modex.io.vn/install.ps1", body)
            self.assertIn("modex-cloud_0.1.0-dev.92_linux_{amd64,arm64}.tar.gz", body)
            self.assertIn("`versionCode 148`", body)
            self.assertIn("### Desktop App & Web UI", body)
            self.assertIn("modex-desktop_0.1.0-dev.92_linux_amd64.deb", body)
            self.assertIn("modex-desktop_0.1.0-dev.92_darwin_arm64.dmg", body)
            self.assertIn("modex-desktop_0.1.0-dev.92_windows_amd64-setup.exe", body)
            self.assertIn("- feat(cloud): harden limits (abc123)", body)
            self.assertIn("- feat(doctor): add diagnostics (def456)", body)
            self.assertIn(f"| `modex-0.1.0-dev.92.apk` | `{DIGEST_A}` |", body)
            self.assertIn(f"| `modex_0.1.0-dev.92_linux_amd64.tar.gz` | `{DIGEST_B}` |", body)
            self.assertIn(f"| `modex-cloud_0.1.0-dev.92_linux_amd64.tar.gz` | `{DIGEST_C}` |", body)

    def test_stable_tag_omits_prerelease_banner_and_caps_commits(self):
        commits = [f"commit {i} (sha{i})" for i in range(45)]
        out = grn.render_release_notes(tag="v1.0.0", version_code=2000, commits=commits)
        self.assertIn("## Modex v1.0.0", out)
        self.assertNotIn("Pre-release build", out)
        self.assertIn("- commit 29 (sha29)", out)
        self.assertNotIn("commit 30", out)
        self.assertNotIn("### SHA-256 Checksums", out)

    def test_rejects_invalid_tag_and_missing_input_files(self):
        with self.assertRaises(ValueError):
            grn.validate_tag("bad tag/../../etc")
        with tempfile.TemporaryDirectory() as tmp:
            missing = Path(tmp) / "does-not-exist"
            with self.assertRaises(SystemExit):
                grn.main(["--tag", "v0.1.0-dev.92", "--checksums", str(missing)])
            with self.assertRaises(SystemExit):
                grn.main(["--tag", "v0.1.0-dev.92", "--commits-file", str(missing)])

    def test_escapes_html_outside_backticks_and_validates_checksums(self):
        out = grn.render_release_notes(
            tag="v0.1.0-dev.92",
            commits=["fix(ui): preserve <Prefix> tags inside `<KeptTag>` (abc123)"],
            checksums=[("bad`file|name.apk", DIGEST_A)],
        )
        self.assertIn("- fix(ui): preserve &lt;Prefix&gt; tags inside `<KeptTag>` (abc123)", out)
        self.assertIn(f"| `badfile\\|name.apk` | `{DIGEST_A}` |", out)
        with self.assertRaises(ValueError):
            grn.parse_checksums("shortdigest  modex.apk\n")

    def test_collect_git_commits_and_rejects_flag_like_prev_tag(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            env = {
                "GIT_AUTHOR_NAME": "Test",
                "GIT_AUTHOR_EMAIL": "test@example.com",
                "GIT_COMMITTER_NAME": "Test",
                "GIT_COMMITTER_EMAIL": "test@example.com",
                "PATH": "/usr/bin:/bin:/usr/local/bin",
            }
            subprocess.check_call(["git", "init", "-q"], cwd=repo, env=env)
            (repo / "a.txt").write_text("1\n", encoding="utf-8")
            subprocess.check_call(["git", "add", "a.txt"], cwd=repo, env=env)
            subprocess.check_call(["git", "commit", "-q", "-m", "chore: baseline"], cwd=repo, env=env)
            subprocess.check_call(["git", "tag", "v0.1.0-dev.91"], cwd=repo, env=env)
            (repo / "a.txt").write_text("2\n", encoding="utf-8")
            subprocess.check_call(["git", "add", "a.txt"], cwd=repo, env=env)
            subprocess.check_call(["git", "commit", "-q", "-m", "feat(site): add proof 7"], cwd=repo, env=env)
            subprocess.check_call(["git", "tag", "v0.1.0-dev.92"], cwd=repo, env=env)

            commits = grn.collect_git_commits(repo, "v0.1.0-dev.92")
            self.assertEqual(len(commits), 1)
            self.assertIn("feat(site): add proof 7", commits[0])
            with self.assertRaises(ValueError):
                grn.collect_git_commits(repo, "v0.1.0-dev.92", prev_tag="--all")


if __name__ == "__main__":
    unittest.main()
