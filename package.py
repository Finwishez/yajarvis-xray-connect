#!/usr/bin/env python3
"""Deterministic release assembly; explicit allowlist, no local runtime data."""
import gzip, hashlib, io, json, os, stat, struct, subprocess, tarfile, zipfile
from pathlib import Path
root=Path(__file__).resolve().parent
out=root/'dist';out.mkdir(exist_ok=True)
sources=['.gitignore','smoke_process.py','smoke_beta.py','BETA-QA.md','CHANGELOG.md','RELEASE-NOTES.md','SECURITY.md','pool.go','pool_test.go','diagnostics.go','diagnostics_test.go','fast.go','fast_test.go','reliability026_test.go','trust.go','trust_test.go','xhttp.go','xhttp_test.go','engine.go','profile.go','main.go','main_test.go','go.mod','go.sum','plugin.json','README.md','LICENSE','build.sh','package.py']
assert (root/'vendor/modules.txt').is_file(), 'run go mod vendor first'
vendor=[p for p in (root/'vendor').rglob('*') if p.is_file()]
licenses=[p for p in vendor if p.name.upper().startswith(('COPYING','LICENSE','NOTICE','COPYRIGHT','PATENTS'))]
assert any('xtls/xray-core/' in p.as_posix() for p in licenses)
go_license=Path(subprocess.check_output(['go','env','GOROOT'],text=True).strip(),'LICENSE').read_bytes()
notices=b'Xray Connect is distributed under MIT. Linked third-party software retains its own terms. Sources are provided in corresponding-source.tar.gz. Exact versions and hashes are in go.mod, go.sum, and vendor/modules.txt.\n\nGo standard library and runtime:\n'+go_license
for p in sorted(licenses):
 notices+=b'\n\n'+p.relative_to(root).as_posix().encode()+b'\n'+p.read_bytes()
manifest=json.loads((root/'plugin.json').read_text());archives=[]
for arch,cls,machine in [('arm64',2,183),('armv7',1,40)]:
 binary=(out/('xray-connect-'+arch)).read_bytes(); assert binary[:6]==b'\x7fELF'+bytes([cls,1]) and struct.unpack_from('<H',binary,18)[0]==machine
 content={'plugin.json':json.dumps(dict(manifest,arch=arch),ensure_ascii=False).encode(),manifest['main']:binary,'LICENSE':(root/'LICENSE').read_bytes(),'THIRD-PARTY-NOTICES.txt':notices,'README.md':(root/'README.md').read_bytes()}
 path=out/('jarvis-plugin-'+arch+'.zip')
 with zipfile.ZipFile(path,'w') as z:
  for n,b in content.items():
   i=zipfile.ZipInfo(n,(1980,1,1,0,0,0));i.create_system=3;i.external_attr=(stat.S_IFREG | (0o755 if n==manifest['main'] else 0o644))<<16;z.writestr(i,b,zipfile.ZIP_DEFLATED,9)
 with zipfile.ZipFile(path) as z:assert z.testzip() is None and sum(i.file_size for i in z.infolist())<48<<20
 assert path.stat().st_size<24<<20;archives.append(path)
path=out/'corresponding-source.tar.gz'
with path.open('wb') as f,gzip.GzipFile(filename='',fileobj=f,mode='wb',mtime=0) as g,tarfile.open(fileobj=g,mode='w|',format=tarfile.PAX_FORMAT) as tar:
 for rel in sorted(sources+[p.relative_to(root).as_posix() for p in vendor]+['THIRD-PARTY-NOTICES.txt']):
  p=root/rel
  if rel=='THIRD-PARTY-NOTICES.txt':b=notices
  else:
   assert p.resolve().is_relative_to(root) and not p.is_symlink();b=p.read_bytes()
  i=tarfile.TarInfo('xray-connect/'+rel);i.size=len(b);i.mode=0o755 if rel=='build.sh' else 0o644;i.mtime=0;tar.addfile(i,io.BytesIO(b))
archives.append(path)
with (out/'SHA256SUMS').open('w',encoding='ascii') as f:
 for p in archives:
  with p.open('rb') as r:d=hashlib.file_digest(r,'sha256').hexdigest()
  f.write(d+'  '+p.name+'\n');print(p.name,p.stat().st_size,d)
