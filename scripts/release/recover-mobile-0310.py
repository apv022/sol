"""One-use recovery of the second half of run 50174571205. Default is read only.

Run from the Sol checkout with gh, Go, apksigner and aapt2 on PATH.
Only the already published desktop tag can anchor this recovery. The current
Sol head must be the reviewed descendant and the Mobile head must still be
the exact split. No version allocation, rebuilding, retagging or asset edits.
"""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import time

SOL = '13ec6e9493c84f65f2af0f7930f204e15875f76d'
HEAD = '937dcbfbc25fd23b170b32445dc99943f3e16bdb'
MOBILE = 'c3d4f31d36a2eae45fe92947856738d181488c52'
DRAFT = 487133101
APK = 'sol-android-arm64.apk'
CHANNEL = 'sol-channel.bin'
CERT = '94c19905dcdafc2da652e5b54785b0d9d94bc7a472a032a833973b8db5aa9602'
# Reviewed asset IDs and digests. Pin the signed records themselves, including
# Mobile sequences 1797544972 -> 1797547571, in addition to releasecheck.
DESKTOP = {
    'SHA256SUMS': (898210451, '8c5a59091ccff8b1a295a214d110805ae38738e0d880eb45a7594011ff6b7c2e'),
    'sol-android-arm64.apk': (898210449, '950ce5881caea3b61ae7f205b7cf7950b392b6d0caec1c136b3dfaa463ddfdc2'),
    'sol-channel.bin': (898210454, '71d4be78fdeaace55794f3bd3aeee4a1430e1ee05fd3e7bbb7dd51d9fa8b31e5'),
    'sol-darwin-amd64': (898210450, 'ad4633236ba802a9a72282b93e0ca73c0d12b338b484cc75ee275e90a6d105c8'),
    'sol-darwin-arm64': (898210455, '8cd6dfa38760445f8376d1baf7fbd17eb1ed1bb0bb8167a656492c89c0a91d83'),
    'sol-linux-amd64': (898210498, '77bdcbef03f66e3e970a5ac1ff82d41790310736763c857b7726a26fcce0e011'),
    'sol-linux-arm64': (898210497, '5dce49ad500c21f7829873027be41761d822ad202bfb20d2bdfb7d94f4a2b784'),
    'sol-windows-amd64.exe': (898210513, '8e9d17c0380f47efc164f8d005a546d09330d397206515c278681ea900cb43e8'),
}
OLD = {
    'SHA256SUMS': (898047118, '7ca5316cd7dfadc27ff0a9fc42168d2691fa011c5abab910efb0a5e71b22c5ea'),
    'sol-android-arm64.apk': (898047122, '6b30de2685a5b1843e072dce82545dc076dae69a1b50ce2687b50e153d819965'),
    'sol-channel.bin': (898047119, '3ab5331ed6e756604831f1fcc15c2df3febf2307ef742db7525fb4d5c47dace3'),
}
NEW = {
    'SHA256SUMS': (898210879, 'e027ba45a4e1389913cf257e7e07caf90328024bfa3a43d63f09909278c53525'),
    'sol-android-arm64.apk': (898210877, '950ce5881caea3b61ae7f205b7cf7950b392b6d0caec1c136b3dfaa463ddfdc2'),
    'sol-channel.bin': (898210868, '0e33caa15a0bb50d924e3194764034e28df90b3bd9887c7b1bfcad82c5d5ac41'),
}


def require(ok, gate):
    if not ok:
        raise ValueError(gate)


def run(*cmd):
    return subprocess.check_output(cmd, text=True).strip()


def api(repo, path):
    return json.loads(run('gh', 'api', 'repos/apv022/' + repo + ('/' + path if path else '')))


def check_release(data, rid, version, commit, pins, draft=False):
    require(data['id'] == rid and data['tag_name'] == version and
            data['target_commitish'] == 'main' and data['draft'] is draft and
            data['prerelease'] is False and data['body'] == 'Signed build of ' + commit,
            'release identity or state')
    assets = data['assets']
    require(len(assets) == len(pins) and all(a['state'] == 'uploaded' for a in assets)
            and {a['name']: (a['id'], a['digest']) for a in assets} ==
            {k: (i, 'sha256:' + h) for k, (i, h) in pins.items()}, 'asset inventory')


def check_heads(head, mobile, desktop_tag, mobile_tag, split_tree, source_tree):
    require((head, mobile, desktop_tag, mobile_tag) == (HEAD, MOBILE, SOL, MOBILE)
            and split_tree == source_tree, 'branch, tag or subtree drift')


def snapshot(published=False):
    def tag(repo, oid):
        ref = api(repo, 'git/ref/tags/v0.3.10')['object']
        require(ref['type'] == 'tag' and ref['sha'] == oid, 'tag replaced')
        return api(repo, 'git/tags/' + oid)['object']['sha']

    for repo in ('sol', 'sol-mobile'):
        require(api(repo, '')['default_branch'] == 'main', 'default branch')
    check_heads(api('sol', 'commits/main')['sha'], api('sol-mobile', 'commits/main')['sha'],
                tag('sol', '9f797c9e87ea1ccb82218ba53aa6b7dd16afc282'),
                tag('sol-mobile', '3165404ebd6cd7285de465f43709547531f79113'),
                api('sol-mobile', 'commits/' + MOBILE)['commit']['tree']['sha'],
                run('git', 'rev-parse', SOL + ':android'))
    check_release(api('sol', 'releases/latest'), 487132979, 'v0.3.10', SOL, DESKTOP)
    latest = api('sol-mobile', 'releases/latest')
    if published:
        check_release(latest, DRAFT, 'v0.3.10', MOBILE, NEW)
    else:
        check_release(latest, 487091020, 'v0.3.9', '83665ac3ff301072e54356a24ece496263c5aeae', OLD)
    check_release(api('sol-mobile', 'releases/' + str(DRAFT)), DRAFT, 'v0.3.10',
                  MOBILE, NEW, not published)


def check_apk(badging, signature, version, code):
    require(badging.startswith(f"package: name='app.sol' versionCode='{code}' versionName='{version}' ")
            and "native-code: 'arm64-v8a'" in badging.splitlines(), 'Android identity')
    require('Number of signers: 1' in signature.splitlines() and
            'Signer #1 certificate SHA-256 digest: ' + CERT in signature.splitlines() and
            all('Verified using v%d scheme (APK Signature Scheme v%d): true' % (n, n)
                in signature.splitlines() for n in (2, 3)), 'APK signature')


def verify(root, folder, repo, version, pins):
    dest = root / folder
    run('gh', 'release', 'download', 'v' + version, '-R', 'apv022/' + repo, '-D', dest)
    require({p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in dest.iterdir()}
            == {k: h for k, (_, h) in pins.items()}, 'download digest')
    print(run(root / 'releasecheck', repo, version, dest), flush=True)
    check_apk(run('aapt2', 'dump', 'badging', dest / APK),
              run('apksigner', 'verify', '--verbose', '--print-certs', dest / APK),
              version, 31099 if version == '0.3.10' else 30999)


def endpoint(repo, pins):
    for name in (CHANNEL, APK, 'SHA256SUMS'):
        # Match githubLatest.Latest, including revalidation of cached redirects.
        for attempt in range(13):
            data = subprocess.check_output([
                'curl', '-fsSL', '--proto', '=https', '-H', 'Cache-Control: no-cache',
                f'https://github.com/apv022/{repo}/releases/latest/download/{name}'])
            digest = hashlib.sha256(data).hexdigest()
            if digest == pins[name][1]:
                break
            # Only a known pre-promotion redirect may have a propagation delay.
            # Retry reads only. Never repeat publication or accept stale bytes.
            require(pins is NEW and digest == OLD[name][1] and attempt < 12,
                    'public ' + repo + '/' + name)
            time.sleep(10)


def recover(root, promote):
    require(run('git', 'rev-parse', 'HEAD') == HEAD and
            run('git', 'branch', '--show-current') == 'main', 'local checkout')
    run('git', 'merge-base', '--is-ancestor', SOL, HEAD)
    job = api('sol', 'actions/runs/50174571205')
    require(job['head_sha'] == SOL and job['head_branch'] == 'main' and
            job['run_attempt'] == 1 and job['event'] == 'push' and
            job['actor']['login'] == 'apv022' and job['path'] == '.github/workflows/latest.yml'
            and job['conclusion'] == 'failure', 'original run')
    jobs = api('sol', 'actions/runs/50174571205/jobs')['jobs']
    require({(j['id'], j['name'], j['conclusion']) for j in jobs} >= {
        (154733138235, 'check', 'success'), (154735458667, 'release', 'failure')}, 'original jobs')
    snapshot()
    # Compile the validators from the original tracked tree, never from local edits.
    source = root / 'original'
    source.mkdir()
    subprocess.run(['tar', '-x', '-C', source], check=True,
                   input=subprocess.check_output(['git', 'archive', SOL]))
    for target, name in (('./cmd/releasecheck', 'releasecheck'), ('./scripts/release/compat', 'compat')):
        subprocess.run(['go', 'build', '-buildvcs=false', '-mod=readonly', '-o', root / name, target], cwd=source, check=True)
    verify(root, 'sol', 'sol', '0.3.10', DESKTOP)
    verify(root, 'prior', 'sol-mobile', '0.3.9', OLD)
    verify(root, 'sol-mobile', 'sol-mobile', '0.3.10', NEW)
    run(root / 'compat', root)
    endpoint('sol', DESKTOP)
    endpoint('sol-mobile', OLD)
    snapshot()
    print('Verified original split, packages, signer, release inventories and Latest', flush=True)
    if promote:
        result = json.loads(run('gh', 'api', '--method', 'PATCH',
                           'repos/apv022/sol-mobile/releases/487133101',
                           '-F', 'draft=false', '-f', 'make_latest=true'))
        check_release(result, DRAFT, 'v0.3.10', MOBILE, NEW)
        verify_published()


def verify_published():
    snapshot(True)
    endpoint('sol', DESKTOP)
    endpoint('sol-mobile', NEW)
    print('Public Latest verified on both repositories')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    action = parser.add_mutually_exclusive_group()
    action.add_argument('--publish-487133101', action='store_true')
    action.add_argument('--verify-published', action='store_true')
    args = parser.parse_args()
    if args.verify_published:
        verify_published()
    else:
        with tempfile.TemporaryDirectory() as tmp:
            recover(Path(tmp), args.publish_487133101)
