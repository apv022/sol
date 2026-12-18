"""Offline rejection tests for the 0.3.10 recovery procedure."""
import runpy
import unittest
from unittest.mock import patch
import hashlib
from pathlib import Path
from types import SimpleNamespace

r = SimpleNamespace(**runpy.run_path(str(Path(__file__).with_name('recover-mobile-0310.py'))))


class Recovery(unittest.TestCase):
    def test_branch_and_tags(self):
        pins = [r.HEAD, r.MOBILE, r.SOL, r.MOBILE, 'tree', 'tree']
        r.check_heads(*pins)
        for i in range(len(pins)):
            changed = pins.copy()
            changed[i] = 'other'
            with self.assertRaises(ValueError):
                r.check_heads(*changed)

    def test_draft(self):
        assets = [dict(name=name, state='uploaded', id=i, digest='sha256:' + h)
                  for name, (i, h) in r.NEW.items()]
        data = dict(id=r.DRAFT, target_commitish='main', draft=True, prerelease=False,
                    tag_name='v0.3.10', body='Signed build of ' + r.MOBILE, assets=assets)
        args = (r.DRAFT, 'v0.3.10', r.MOBILE, r.NEW, True)
        r.check_release(data, *args)
        for patch in [dict(draft=False), dict(id=0), dict(prerelease=True),
                      dict(body='other source'), dict(tag_name='v0.3.11'),
                      dict(assets=assets[:-1]), dict(assets=assets + assets[:1])]:
            with self.assertRaises(ValueError):
                r.check_release(data | patch, *args)
        for patch in [dict(digest='other'), dict(state='pending'), dict(id=0)]:
            with self.assertRaises(ValueError):
                r.check_release(data | dict(assets=[assets[0] | patch] + assets[1:]), *args)

    def test_stale_redirect(self):
        def pins(body):
            return {key: (0, hashlib.sha256(body).hexdigest()) for key in r.NEW}

        new = pins(b'new')
        with patch.dict(r.endpoint.__globals__, NEW=new, OLD=pins(b'old')), \
                patch.object(r.time, 'sleep') as wait, \
                patch.object(r.subprocess, 'check_output') as download:
            download.side_effect = [b'old', b'new', b'new', b'new']
            r.endpoint('sol-mobile', new)
            wait.assert_called_once_with(10)
            download.side_effect = [b'unrecognized']
            with self.assertRaises(ValueError):
                r.endpoint('sol-mobile', new)
            download.side_effect = [b'old'] * 13
            with self.assertRaises(ValueError):
                r.endpoint('sol-mobile', new)

    def test_android(self):
        pkg = "package: name='app.sol' versionCode='31099' versionName='0.3.10' sdk\nnative-code: 'arm64-v8a'"
        sig = 'Number of signers: 1\nSigner #1 certificate SHA-256 digest: ' + r.CERT
        for n in (2, 3):
            sig += '\nVerified using v%d scheme (APK Signature Scheme v%d): true' % (n, n)
        r.check_apk(pkg, sig, '0.3.10', 31099)
        for item in ['31099', '0.3.10', 'app.sol', 'arm64-v8a', r.CERT, 'true', 'signers: 1']:
            with self.assertRaises(ValueError):
                r.check_apk(pkg.replace(item, 'wrong'), sig.replace(item, 'wrong'), '0.3.10', 31099)


if __name__ == '__main__':
    unittest.main()
