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
    def _populate_dist(
        self,
        root: Path,
        *,
        windows_entries=('modex.exe', 'modex-host.exe'),
        cloud_entries=('modex-cloud',),
        cloud_mode=0o755,
    ) -> None:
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
            if cloud_entries is not None:
                cloud_path = root / f'modex-cloud_{version}_linux_{arch}.tar.gz'
                with tarfile.open(cloud_path, 'w:gz') as tar:
                    for binary in cloud_entries:
                        data = b'cloud'
                        info = tarfile.TarInfo(binary)
                        info.size = len(data)
                        info.mode = cloud_mode
                        tar.addfile(info, io.BytesIO(data))
            zip_path = root / f'modex_{version}_windows_{arch}.zip'
            with zipfile.ZipFile(zip_path, 'w') as zf:
                for entry in windows_entries:
                    zf.writestr(entry, b'exe')
            for ext in ('deb', 'rpm'):
                (root / f'modex_{version}_{arch}.{ext}').write_bytes(b'pkg')
        # Mirror GoReleaser intermediate binary build directories in dist/.
        (root / 'modex-cloud_linux_amd64_v1').mkdir(exist_ok=True)
        (root / 'modex-cloud_linux_arm64_v8.0').mkdir(exist_ok=True)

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

    def test_rejects_missing_cloud_archive(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist, cloud_entries=None)
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)

    def test_rejects_non_executable_cloud_binary(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist, cloud_mode=0o644)
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)

    def test_rejects_empty_cloud_archive(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist, cloud_entries=())
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)

    def test_rejects_duplicate_and_stray_non_linux_cloud_archives(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist)
            dup = dist / 'modex-cloud_0.1.0-other_linux_amd64.tar.gz'
            dup.write_bytes((dist / 'modex-cloud_0.1.0-test_linux_amd64.tar.gz').read_bytes())
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)
        with tempfile.TemporaryDirectory() as tmp:
            dist = Path(tmp)
            self._populate_dist(dist)
            (dist / 'modex-cloud_0.1.0-test_darwin_arm64.tar.gz').write_bytes(b'stray')
            with self.assertRaises(ValueError):
                verify_native_packages.verify(dist)

    def test_verify_embedded_web_ui_positive_and_negative(self):
        import json
        from http.server import BaseHTTPRequestHandler, HTTPServer
        import threading

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._populate_dist(root)
            tar_path = root / 'modex_0.1.0-test_linux_amd64.tar.gz'

            token = 'secret-bridge-token'
            require_auth = True

            class _Handler(BaseHTTPRequestHandler):
                def do_GET(self):
                    if self.path != '/api/config':
                        self.send_response(404)
                        self.end_headers()
                        return
                    auth = self.headers.get('Authorization', '')
                    if require_auth and auth != f'Bearer {token}':
                        self.send_response(401)
                        self.end_headers()
                        return
                    self.send_response(200)
                    self.end_headers()
                    self.wfile.write(b'{}')

                def log_message(self, *args):
                    pass

            srv = HTTPServer(('127.0.0.1', 0), _Handler)
            srv_thread = threading.Thread(target=srv.serve_forever, daemon=True)
            srv_thread.start()
            try:
                port = srv.server_address[1]
                handshake = {'url': f'http://127.0.0.1:{port}', 'ws_url': f'ws://127.0.0.1:{port}/ws', 'token': token}

                class _FakeProc:
                    def __init__(self, rc=0, payload=None):
                        self.stdout = io.StringIO(json.dumps(payload or handshake) + '\n')
                        self.stdin = io.StringIO()
                        self.stderr = io.StringIO('boom')
                        self._rc = rc
                        self._polled = None

                    def poll(self):
                        return self._polled

                    def wait(self, timeout=None):
                        self._polled = self._rc
                        return self._rc

                    def kill(self):
                        self._polled = -9

                with mock.patch('verify_native_packages.subprocess.Popen', return_value=_FakeProc(0)):
                    verify_native_packages._verify_desktop_bridge(tar_path)

                require_auth = False
                with mock.patch('verify_native_packages.subprocess.Popen', return_value=_FakeProc(0)):
                    with self.assertRaises(ValueError):
                        verify_native_packages._verify_desktop_bridge(tar_path)

                require_auth = True
                with mock.patch('verify_native_packages.subprocess.Popen', return_value=_FakeProc(1)):
                    with self.assertRaises(ValueError):
                        verify_native_packages._verify_desktop_bridge(tar_path)
            finally:
                srv.shutdown()
                srv.server_close()
