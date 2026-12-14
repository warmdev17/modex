"""Unit tests for native package verification matrix."""
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock
import zipfile

import verify_native_packages


class VerifyNativePackagesTests(unittest.TestCase):
    def _populate_dist(self, root: Path, *, windows_entries=('modex.exe', 'modex-host.exe')) -> None:
        version = '0.1.0-test'
        for platform in ('linux', 'darwin'):
            for arch in ('amd64', 'arm64'):
                tar_path = root / f'modex_{version}_{platform}_{arch}.tar.gz'
                with tarfile.open(tar_path, 'w:gz') as tar:
                    for binary in ('modex', 'modex-host'):
                        data = b'bin'
                        info = tarfile.TarInfo(binary)
                        info.size = len(data)
                        info.mode = 0o755
                        tar.addfile(info, io.BytesIO(data))
        for arch in ('amd64', 'arm64'):
            zip_path = root / f'modex_{version}_windows_{arch}.zip'
            with zipfile.ZipFile(zip_path, 'w') as zf:
                for entry in windows_entries:
                    zf.writestr(entry, b'exe')
            for ext in ('deb', 'rpm'):
                (root / f'modex_{version}_{arch}.{ext}').write_bytes(b'pkg')

    def _fake_subprocess(self, cmd, text=True):
        if cmd[0] == 'dpkg-deb':
            return 'drwxr-xr-x root/root ./usr/bin/\n-rwxr-xr-x ./usr/bin/modex\n-rwxr-xr-x ./usr/bin/modex-host\n'
        if cmd[0] == 'bsdtar':
            return '/usr/bin/modex\n/usr/bin/modex-host\n'
        raise AssertionError(f'unexpected command: {cmd}')

    def test_accepts_windows_zip_with_both_binaries(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist)
            with mock.patch('verify_native_packages.subprocess.check_output', side_effect=self._fake_subprocess):
                verify_native_packages.verify(dist)

    def test_rejects_windows_zip_missing_host_binary(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist, windows_entries=('modex.exe',))
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)

    def test_rejects_windows_zip_missing_client_binary(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist, windows_entries=('modex-host.exe',))
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)
