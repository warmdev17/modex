"""Check the release matrix and archive contents without executing foreign binaries."""
from pathlib import Path
import argparse
import json
import os
import tarfile
import tempfile
import threading
import urllib.error
import urllib.request
import zipfile
import subprocess


def _verify_desktop_bridge(linux_amd64_tar: Path) -> None:
    with tempfile.TemporaryDirectory() as tmp_dir:
        tmp = Path(tmp_dir)
        home_dir = tmp / "home"
        home_dir.mkdir(parents=True, exist_ok=True)
        modex_bin = tmp / "modex"
        with tarfile.open(linux_amd64_tar, "r:gz") as archive:
            member = archive.getmember("modex")
            extracted = archive.extractfile(member)
            if extracted is None:
                raise ValueError("failed extracting modex binary for desktop bridge smoke check")
            with extracted:
                modex_bin.write_bytes(extracted.read())
        modex_bin.chmod(0o755)

        proc = subprocess.Popen(
            [str(modex_bin), "__desktop-bridge", "--exit-on-stdin-eof", "--listen", "127.0.0.1:0"],
            cwd=str(home_dir),
            env={"HOME": str(home_dir), "PATH": os.environ.get("PATH", "/usr/bin:/bin")},
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            assert proc.stdout is not None and proc.stdin is not None
            lines: list[str] = []

            def _read_first_line() -> None:
                assert proc.stdout is not None
                lines.append(proc.stdout.readline().strip())

            reader = threading.Thread(target=_read_first_line, daemon=True)
            reader.start()
            reader.join(timeout=10.0)
            if reader.is_alive() or not lines:
                raise TimeoutError("timed out waiting for modex __desktop-bridge handshake")
            cfg = json.loads(lines[0])
            url = str(cfg.get("url") or "").rstrip("/")
            ws_url = str(cfg.get("ws_url") or "")
            token = str(cfg.get("token") or "")
            if not url.startswith("http://127.0.0.1:") or not ws_url.startswith("ws://127.0.0.1:") or not token:
                raise ValueError(f"unexpected __desktop-bridge handshake: {cfg!r}")
            try:
                urllib.request.urlopen(url + "/api/client-config", timeout=5.0)
                raise ValueError("expected 401 on unauthenticated /api/client-config")
            except urllib.error.HTTPError as exc:
                if exc.code != 401:
                    raise ValueError(f"expected 401 on unauthenticated /api/client-config, got {exc.code}") from exc
            req = urllib.request.Request(url + "/api/client-config", headers={"Authorization": f"Bearer {token}"})
            with urllib.request.urlopen(req, timeout=5.0) as resp:
                if resp.status != 200:
                    raise ValueError(f"expected HTTP 200 from authenticated /api/client-config, got {resp.status}")
            proc.stdin.close()
            rc = proc.wait(timeout=5.0)
            if rc != 0:
                stderr_tail = proc.stderr.read() if proc.stderr else ""
                raise ValueError(f"modex __desktop-bridge exited with {rc}: {stderr_tail}")
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5.0)


def verify(root, *, verify_bridge=False):
    for platform in ('linux', 'darwin', 'windows'):
        for arch in ('amd64', 'arm64'):
            extension = 'zip' if platform == 'windows' else 'tar.gz'
            matches = list(root.glob(f'modex_*_{platform}_{arch}.{extension}'))
            if len(matches) != 1:
                raise ValueError(f'missing or duplicate {platform}/{arch} archive')
            if extension == 'zip':
                with zipfile.ZipFile(matches[0]) as archive: names = set(archive.namelist())
                if 'modex.exe' not in names or 'modex-host.exe' not in names:
                    raise ValueError('Windows archive must contain both modex.exe and modex-host.exe')
            else:
                with tarfile.open(matches[0]) as archive:
                    names = set(archive.getnames())
                    if 'modex-cloud' in names:
                        raise ValueError('native archive must not contain modex-cloud')
                    for binary in ('modex', 'modex-host'):
                        try:
                            item = archive.getmember(binary)
                        except KeyError as exc:
                            raise ValueError(f'archive lacks {binary} binary') from exc
                        if not item.isfile() or not item.mode & 0o111:
                            raise ValueError('archive lacks executable sibling binaries')
    expected_cloud = set()
    for arch in ('amd64', 'arm64'):
        cloud_matches = list(root.glob(f'modex-cloud_*_linux_{arch}.tar.gz'))
        if len(cloud_matches) != 1:
            raise ValueError(f'missing or duplicate linux/{arch} cloud archive')
        expected_cloud.add(cloud_matches[0])
        with tarfile.open(cloud_matches[0]) as archive:
            try:
                item = archive.getmember('modex-cloud')
            except KeyError as exc:
                raise ValueError('cloud archive lacks modex-cloud binary') from exc
            if not item.isfile() or not item.mode & 0o111:
                raise ValueError('cloud archive lacks executable modex-cloud binary')
    if {p for p in root.glob('modex-cloud_*') if p.is_file()} != expected_cloud:
        raise ValueError('unexpected non-Linux or stray modex-cloud archive')
    for arch in ('amd64', 'arm64'):
        for extension in ('deb', 'rpm'):
            matches = list(root.glob(f'modex_*_{arch}.{extension}'))
            if len(matches) != 1: raise ValueError(f'missing {arch} {extension}')
            if extension == 'deb':
                listing = subprocess.check_output(['dpkg-deb', '-c', str(matches[0])], text=True)
                if './usr/bin/modex\n' not in listing or './usr/bin/modex-host\n' not in listing:
                    raise ValueError('DEB lacks sibling binaries')
            else:
                listing = subprocess.check_output(['bsdtar', '-tf', str(matches[0])], text=True).splitlines()
                if set(listing) != {'/usr/bin/modex', '/usr/bin/modex-host'}:
                    raise ValueError('RPM must contain exactly the sibling binaries')
    if verify_bridge:
        linux_tar = list(root.glob('modex_*_linux_amd64.tar.gz'))
        if len(linux_tar) != 1:
            raise ValueError('expected single linux/amd64 archive for desktop bridge check')
        _verify_desktop_bridge(linux_tar[0])
        print('Verified internal desktop bridge handshake and bearer auth check')
    print('Verified six native archives, two cloud archives, and four Linux packages')

if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('directory', type=Path)
    parser.add_argument('--verify-bridge', '--verify-embedded-ui', dest='verify_bridge', action='store_true')
    args = parser.parse_args()
    verify(args.directory, verify_bridge=args.verify_bridge)
