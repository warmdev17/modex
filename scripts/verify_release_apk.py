"""Verify release APK identity, version and its privately provisioned signing identity."""
import argparse
import os
from pathlib import Path
import re
import subprocess


FCM_REQUIRED_RESOURCES = (
    'dev.modex:string/google_app_id',
    'dev.modex:string/gcm_defaultSenderId',
    'dev.modex:string/project_id',
)


def validate(badging, signatures, version, code, expected_cert, resources=None, require_fcm=False, require_adaptive_icon=False):
    match = re.search(r"^package: name='([^']+)' versionCode='([^']+)' versionName='([^']+)'", badging, re.M)
    if not match or match.groups() != ('dev.modex', str(code), version):
        raise ValueError('APK package/version does not match release')
    expected = expected_cert.replace(':', '').lower()
    if not re.fullmatch('[0-9a-f]{64}', expected):
        raise ValueError('APK signing certificate does not match configured release identity')
    legacy_certs = re.findall(r'^Signer #\d+ certificate SHA-256 digest: ([0-9a-fA-F]+)$', signatures, re.M)
    if legacy_certs:
        if [c.lower() for c in legacy_certs] != [expected]:
            raise ValueError('APK signing certificate does not match configured release identity')
    else:
        signer_count = re.search(r'^Number of signers: (\d+)$', signatures, re.M)
        if signer_count and signer_count.group(1) != '1':
            raise ValueError('APK signing certificate does not match configured release identity')
        scheme_certs = re.findall(r'^V\d+(?:\.\d+)? Signer: certificate SHA-256 digest: ([0-9a-fA-F]+)$', signatures, re.M)
        if not scheme_certs or set(c.lower() for c in scheme_certs) != {expected}:
            raise ValueError('APK signing certificate does not match configured release identity')
    if require_fcm:
        res_text = resources or ''
        if not all(entry in res_text for entry in FCM_REQUIRED_RESOURCES):
            raise ValueError('APK is missing compiled Firebase/FCM resources')
    if require_adaptive_icon:
        if not re.search(r"^application-icon-65534:'[^']+\.xml'$", badging, re.M):
            raise ValueError('APK is missing compiled adaptive launcher icon XML (anydpi-v26)')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('apk', type=Path)
    parser.add_argument('--version', required=True)
    parser.add_argument('--code', required=True, type=int)
    parser.add_argument('--build-tools', required=True, type=Path)
    parser.add_argument('--require-fcm', action='store_true')
    args = parser.parse_args()
    badging = subprocess.check_output([str(args.build_tools/'aapt'), 'dump', 'badging', str(args.apk)], text=True)
    signatures = subprocess.check_output([str(args.build_tools/'apksigner'), 'verify', '--verbose', '--print-certs', str(args.apk)], text=True)
    resources = None
    if args.require_fcm:
        resources = subprocess.check_output([str(args.build_tools/'aapt'), 'dump', 'resources', str(args.apk)], text=True)
    validate(
        badging,
        signatures,
        args.version,
        args.code,
        os.environ['MODEX_CERT_SHA256'],
        resources=resources,
        require_fcm=args.require_fcm,
        require_adaptive_icon=True,
    )
    print('Verified release APK package, version and signing certificate')

if __name__ == '__main__':
    main()
