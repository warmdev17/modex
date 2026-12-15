"""Check the release matrix and archive contents without executing foreign binaries."""
from pathlib import Path
import argparse
import tarfile
import zipfile
import subprocess


def verify(root):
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
    print('Verified six native archives, two cloud archives, and four Linux packages')

if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('directory', type=Path)
    verify(parser.parse_args().directory)
