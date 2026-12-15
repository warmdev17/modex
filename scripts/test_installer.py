"""Exercise release installer with fake HTTPS downloads and isolated destinations."""
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parent.parent
INSTALLER = Path(__file__).with_name('install.sh').resolve()
PS_INSTALLER = Path(__file__).with_name('install.ps1').resolve()
SITE_INSTALLER = REPO_ROOT / 'site' / 'install.sh'
SITE_PS_INSTALLER = REPO_ROOT / 'site' / 'install.ps1'

class InstallerTest(unittest.TestCase):
    def run_installer(
        self,
        corrupt=False,
        platform='Linux',
        arch='x86_64',
        missing=False,
        symlink=False,
        http_failure=False,
        auto_version=False,
        sha256sums_fallback=False,
        releases_payload=None,
    ):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            tools = root / 'tools'; tools.mkdir()
            fixture = root / 'fixture'; fixture.mkdir()
            version = 'v0.1.0-dev.91' if (auto_version or sha256sums_fallback) else 'v0.1.0-alpha.1'
            ver_num = version.lstrip('v')
            mapped_os = {'Linux': 'linux', 'Darwin': 'darwin'}.get(platform, 'linux')
            mapped_arch = {'x86_64': 'amd64', 'amd64': 'amd64', 'aarch64': 'arm64', 'arm64': 'arm64'}.get(arch, 'amd64')
            name = f'modex_{ver_num}_{mapped_os}_{mapped_arch}.tar.gz'
            archive = fixture / name
            with tarfile.open(archive, 'w:gz') as tar:
                for binary in ('modex', 'modex-host'):
                    if missing and binary == 'modex-host': continue
                    data = b'fixture binary'; item = tarfile.TarInfo(binary); item.size = len(data)
                    if symlink:
                        item.type = tarfile.SYMTYPE; item.linkname = '/nonexistent'; item.size = 0
                    tar.addfile(item, io.BytesIO(data))
            digest = '0'*64 if corrupt else hashlib.sha256(archive.read_bytes()).hexdigest()
            checksum_name = 'SHA256SUMS.txt' if sha256sums_fallback else 'checksums.txt'
            (fixture / checksum_name).write_text(f'{digest}  {name}\n')
            if releases_payload is not None:
                (fixture / 'releases.json').write_text(releases_payload)
            (tools / 'curl').write_text(
                '#!/bin/sh\n'
                'while [ "$#" -gt 0 ]; do case "$1" in https:*) url=$1;; -o) shift; output=$1;; esac; shift; done\n'
                'src="$FIXTURE/${url##*/}"\n'
                '[ -f "$src" ] || exit 22\n'
                'cp "$src" "$output"\n'
            )
            (tools / 'uname').write_text(f'#!/bin/sh\ncase "$1" in -s) echo "{platform}";; -m) echo "{arch}";; esac\n')
            if http_failure: (tools/'curl').write_text('#!/bin/sh\nexit 22\n')
            for p in tools.iterdir(): p.chmod(0o755)
            dest = root / 'install space'; dest.mkdir(); (dest/'modex').write_text('old')
            temp = root/'tmp'; temp.mkdir()
            env = dict(os.environ, PATH=f'{tools}:'+os.environ['PATH'], FIXTURE=str(fixture), TMPDIR=str(temp))
            if auto_version:
                env['MODEX_RELEASES_API'] = 'https://fixture.local/releases.json'
                cmd = ['sh', str(INSTALLER), '--prefix', str(dest)]
            else:
                cmd = ['sh', str(INSTALLER), '--version', version, '--prefix', str(dest)]
            result = subprocess.run(cmd, env=env, capture_output=True, text=True)
            expect_fail = (
                corrupt
                or missing
                or symlink
                or http_failure
                or platform not in ('Linux', 'Darwin')
                or arch not in ('x86_64', 'amd64', 'aarch64', 'arm64')
                or (auto_version and releases_payload is not None and 'UNSAFE_EXPECT_FAIL' in releases_payload)
            )
            if expect_fail:
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual((dest/'modex').read_text(), 'old')
            else:
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual((dest/'modex-host').read_bytes(), b'fixture binary')
                if auto_version:
                    self.assertIn('Installed v0.1.0-dev.91', result.stdout)
                self.assertIn('modex doctor', result.stdout)
            self.assertEqual(list(temp.iterdir()), [])
            self.assertFalse(list(dest.glob('.modex-install.*')))
            return result
    def test_install(self): self.run_installer()
    def test_checksum_failure_preserves_old_binary(self): self.run_installer(corrupt=True)
    def test_unsupported_os(self):
        res = self.run_installer(platform='Windows')
        self.assertIn('install.ps1', res.stderr)
    def test_unsupported_cpu(self): self.run_installer(arch='mips')

    def test_missing_sibling_preserves_install(self): self.run_installer(missing=True)
    def test_symlink_archive_cannot_write_targets(self): self.run_installer(symlink=True)
    def test_http_failure_cleans_temp(self): self.run_installer(http_failure=True)

    def test_macos_arm64_mapping(self): self.run_installer(platform='Darwin', arch='arm64')
    def test_linux_arm64_mapping(self): self.run_installer(arch='aarch64')

    def test_sha256sums_fallback_installs_and_checks_corruption(self):
        self.run_installer(sha256sums_fallback=True)
        self.run_installer(sha256sums_fallback=True, corrupt=True)

    def test_auto_resolves_latest_matching_nondraft_release(self):
        # Include draft release, release with nested objects + fake tag in body, and assets before tag_name.
        payload = json.dumps([
            {
                'draft': True,
                'tag_name': 'v9.9.9-draft',
                'assets': [{'name': 'modex_9.9.9-draft_linux_amd64.tar.gz'}],
            },
            {
                'author': {'login': 'bot', 'name': 'Modex'},
                'tag_name': 'v0.1.0-dev.92',
                'draft': False,
                'assets': [{'name': 'modex-0.1.0-dev.92.apk'}],
            },
            {
                'author': {'login': 'warmdev17', 'name': 'Nested Author'},
                'body': 'Fake embedded {"tag_name":"v9.9.9-evil"} and {braces}',
                'assets': [
                    {'uploader': {'name': 'fake'}, 'name': 'modex-0.1.0-dev.91.apk'},
                    {'name': 'modex_0.1.0-dev.91_linux_amd64.tar.gz'},
                ],
                'draft': False,
                'tag_name': 'v0.1.0-dev.91',
            },
        ])
        self.run_installer(auto_version=True, sha256sums_fallback=True, releases_payload=payload)

    def test_auto_resolve_rejects_unsafe_tag_from_api(self):
        payload = json.dumps([
            {
                'draft': False,
                'body': 'UNSAFE_EXPECT_FAIL',
                'tag_name': 'v1.0.0;rm -rf /',
                'assets': [{'name': 'modex_1.0.0;rm -rf /_linux_amd64.tar.gz'}],
            }
        ])
        self.run_installer(auto_version=True, releases_payload=payload)

    def test_site_installers_match_scripts_and_ps1_contract(self):
        self.assertTrue(SITE_INSTALLER.exists())
        self.assertTrue(SITE_PS_INSTALLER.exists())
        self.assertEqual(INSTALLER.read_bytes(), SITE_INSTALLER.read_bytes())
        self.assertEqual(PS_INSTALLER.read_bytes(), SITE_PS_INSTALLER.read_bytes())

        ps_src = PS_INSTALLER.read_text(encoding='utf-8')
        self.assertIn('Tls12', ps_src)
        self.assertIn('Get-FileHash', ps_src)
        self.assertIn('checksums.txt', ps_src)
        self.assertIn('SHA256SUMS.txt', ps_src)
        self.assertIn('Resolve-SafeLocalPath', ps_src)
        self.assertIn('Install-Executable', ps_src)
        self.assertIn('.stage.', ps_src)
        self.assertIn('.old.', ps_src)
        self.assertNotIn('Invoke-Expression', ps_src)
        self.assertNotIn('iex ', ps_src)
