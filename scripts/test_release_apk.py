import unittest
from verify_release_apk import validate

class ReleaseAPKTest(unittest.TestCase):
    def test_identity(self):
        data = "package: name='dev.modex' versionCode='200' versionName='0.1.0-alpha.1'"
        cert = 'ab'*32
        signatures = 'Signer #1 certificate SHA-256 digest: '+cert
        validate(data, signatures, '0.1.0-alpha.1', 200, cert)
        for badging, sig, version, code, expected in [
            (data.replace('dev.modex', 'another.app'), signatures, '0.1.0-alpha.1', 200, cert),
            (data, signatures, '0.1.0', 200, cert),
            (data, signatures, '0.1.0-alpha.1', 201, cert),
            (data, signatures, '0.1.0-alpha.1', 200, 'cd'*32),
            (data, '', '0.1.0-alpha.1', 200, cert),
        ]:
            with self.assertRaises(ValueError): validate(badging, sig, version, code, expected)

    def test_require_fcm_resources(self):
        data = "package: name='dev.modex' versionCode='200' versionName='0.1.0-alpha.1'"
        cert = 'ab'*32
        signatures = 'Signer #1 certificate SHA-256 digest: '+cert
        resources = (
            'spec resource 0x7f09002a dev.modex:string/gcm_defaultSenderId: flags=0x0\n'
            'spec resource 0x7f09002c dev.modex:string/google_app_id: flags=0x0\n'
            'spec resource 0x7f09006c dev.modex:string/project_id: flags=0x0\n'
        )
        validate(data, signatures, '0.1.0-alpha.1', 200, cert, resources=resources, require_fcm=True)
        for bad_res in (
            '',
            resources.replace('dev.modex:string/project_id', 'dev.modex:string/other'),
        ):
            with self.assertRaises(ValueError):
                validate(data, signatures, '0.1.0-alpha.1', 200, cert, resources=bad_res, require_fcm=True)

    def test_build_tools_37_scheme_signer_format(self):
        data = "package: name='dev.modex' versionCode='1033' versionName='0.1.0-dev.118-preview.3'"
        cert = 'ab'*32
        other = 'cd'*32
        single_v2 = (
            'Number of signers: 1\n'
            f'V2 Signer: certificate SHA-256 digest: {cert}\n'
        )
        validate(data, single_v2, '0.1.0-dev.118-preview.3', 1033, cert)
        multi_scheme_same_cert = (
            'Number of signers: 1\n'
            f'V1 Signer: certificate SHA-256 digest: {cert}\n'
            f'V2 Signer: certificate SHA-256 digest: {cert}\n'
        )
        validate(data, multi_scheme_same_cert, '0.1.0-dev.118-preview.3', 1033, cert)
        for bad_sig in (
            f'Number of signers: 2\nV2 Signer: certificate SHA-256 digest: {cert}\n',
            f'Number of signers: 1\nV2 Signer: certificate SHA-256 digest: {other}\n',
            f'Number of signers: 1\nV1 Signer: certificate SHA-256 digest: {cert}\nV2 Signer: certificate SHA-256 digest: {other}\n',
        ):
            with self.assertRaises(ValueError):
                validate(data, bad_sig, '0.1.0-dev.118-preview.3', 1033, cert)

    def test_require_adaptive_icon(self):
        base = "package: name='dev.modex' versionCode='1077' versionName='0.1.0-dev.126-preview.6'"
        cert = 'ab'*32
        signatures = 'Signer #1 certificate SHA-256 digest: '+cert
        good_badging = (
            base + "\n"
            "application-icon-160:'res/9w.png'\n"
            "application-icon-65534:'res/ab.xml'\n"
        )
        validate(good_badging, signatures, '0.1.0-dev.126-preview.6', 1077, cert, require_adaptive_icon=True)
        for bad_badging in (
            base,
            base + "\napplication-icon-160:'res/9w.png'\napplication-icon-640:'res/o-.png'\n",
            base + "\napplication-icon-65534:'res/ab.png'\n",
        ):
            with self.assertRaises(ValueError):
                validate(bad_badging, signatures, '0.1.0-dev.126-preview.6', 1077, cert, require_adaptive_icon=True)
