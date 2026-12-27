"""Build a local 2.3.0 JP UI overlay after the existing localization build."""
import gc
import hashlib
import json
from pathlib import Path
import sys
import zipfile
import UnityPy


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def redirect(raw, rule):
    if digest(raw) != rule['before']:
        raise ValueError('unreviewed JP input')
    asset = UnityPy.load(raw).assets[0]
    header, = [o for o in asset.objects.values() if o.type.name == 'AssetBundle']
    info = header.read_typetree()
    table = info['m_PreloadTable']
    common, = [i for i, ext in enumerate(asset.externals, 1)
               if ext.name == 'CAB-ff6839bdaa0a08f6894d50a977c8fe86']
    slots = {}
    for label, image, rect, old, new, size, positions in rule['edits']:
        img = asset.objects[int(image)]
        tr = asset.objects[int(rect)]
        it, rt = img.read_typetree(), tr.read_typetree()
        prev = it['m_Sprite']
        if prev['m_PathID'] != int(old) or it['m_GameObject'] != rt['m_GameObject']:
            raise ValueError(label)
        target = dict(m_FileID=common, m_PathID=int(new))
        for pos in positions:
            if table[pos] != prev or slots.setdefault(pos, target) != target:
                raise ValueError('conflicting preload ' + label)
        it['m_Sprite'] = target
        img.save_typetree(it)
        delta = dict(zip(('x','y'), size))
        if rt['m_SizeDelta'] != delta:
            rt['m_SizeDelta'] = delta
            tr.save_typetree(rt)
    for pos, target in slots.items():
        table[pos] = target
    header.save_typetree(info)
    result = asset.parent.save(packer='original')
    # Compare with the complete bundle independently verified against CN prefabs.
    if digest(result) != rule['after']:
        raise ValueError('output differs from reviewed bundle')
    return result


def build(snapshot, localized, dest):
    manifest = Path(__file__).with_name('jp_titles_230.json')
    plan = json.loads(manifest.read_bytes())
    for path, expected in plan['common'].items():
        if digest((snapshot/path).read_bytes()) != expected:
            raise ValueError(path)
    with zipfile.ZipFile(dest, 'x') as archive:
        archive.write(manifest, 'manifest.json')
        for path, rule in plan['files'].items():
            src = localized/path
            if not src.exists():
                src = snapshot/path
            archive.writestr(path, redirect(src.read_bytes(), rule))
            gc.collect()
    with zipfile.ZipFile(dest) as archive:
        for path, rule in plan['files'].items():
            if digest(archive.read(path)) != rule['after']:
                raise ValueError(path)
    print('Verified', len(plan['files']), dest)


def hotfix(snapshot, tested, dest, revision=1):
    if not 1 <= revision < 1024:
        raise ValueError('invalid revision')
    plan = json.loads(Path(__file__).with_name('jp_titles_230.json').read_bytes())
    rows = []
    with zipfile.ZipFile(tested) as inputs, zipfile.ZipFile(dest, 'x') as archive:
        for path, rule in sorted(plan['files'].items()):
            original = (snapshot/path).read_bytes()
            data = inputs.read(path)
            if digest(original) != rule['original'] or digest(data) != rule['after']:
                raise ValueError(path)
            layer = 'ui_art_persistent' if path.startswith('Persistent_Store/') else 'ui_art_install'
            def add(payload, fonts):
                sha = digest(payload)
                archive.writestr('blobs/'+sha, payload)
                rows.append(dict(path=path, layer=layer, original_sha256=rule['original'],
                                 patched_sha256=sha, patched_size=len(payload), fonts=fonts,
                                 base=rule['before']))
            add(data, 'on' if 'art_only' in rule else '')
            if 'art_only' in rule:
                art = redirect(original, dict(rule, before=rule['original'], after=rule['art_only']))
                add(art, 'off')
    chunk = 8*1024*1024
    raw = dest.read_bytes()
    feed = dict(schema=1, region='JP', game='2.3.0', revision=revision,
                baseline='480735f19ff218bcc12ced84b5612482d2adf50ea03bb83abdcca3af2e2f98bf',
                sha256=digest(raw), size=len(raw), parts=[digest(raw[i:i+chunk]) for i in range(0,len(raw),chunk)],
                common=plan['common'], files=rows)
    dest.with_suffix('.json').write_text(json.dumps(feed,separators=(',',':')),encoding='utf8')


if __name__ == '__main__':
    if sys.argv[1]=='hotfix':
        hotfix(*map(Path,sys.argv[2:5]), revision=int(sys.argv[5]) if len(sys.argv)>5 else 1)
    else:
        build(*map(Path, sys.argv[1:]))
