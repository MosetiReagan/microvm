#!/usr/bin/env python3
"""Seed a new demo namespace with generated, explicitly nonbootable test files."""
import json,os,subprocess,tempfile
from pathlib import Path
from microvm_registry import Registry

r=Registry(os.getenv('MVR_URL','http://127.0.0.1:8080'),os.environ['MVR_TOKEN'])
ns=r.request('POST','/namespaces',{'name':'demo'})
r.token=ns['token']
with tempfile.TemporaryDirectory() as tmp:
 root=Path(tmp);(root/'rootfs.ext4').write_bytes(b'DEMO DATA - NOT A BOOTABLE FILESYSTEM\n'*1024)
 cli=os.getenv('MVR_CLI','bin/microvm-registry')
 subprocess.run([cli,'artifact','create',tmp,'--name','demo-rootfs','--namespace','demo','--version','1.0.0'],check=True)
 m=json.loads((root/'manifest.json').read_text());m['artifact']['labels']={'demo':'true'};(root/'manifest.json').write_text(json.dumps(m))
 out=root.parent/(root.name+'.mvar')
 try:
  subprocess.run([cli,'pack',tmp,'-o',str(out)],check=True);r.upload(out)
 finally:out.unlink(missing_ok=True)
r.register_host('demo-host','Simulated demo host',{'architecture':'x86_64','backends':[{'name':'generic'}]},simulated=True)
path=Path('.demo-token');fd=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
with os.fdopen(fd,'w') as f:f.write(ns['token']+'\n')
print('Demo namespace seeded; open the dashboard and use the token in .demo-token (mode 0600).')
