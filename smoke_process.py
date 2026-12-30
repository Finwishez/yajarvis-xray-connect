"""Standalone framed supervisor smoke test: no transit requests and no DNS lookups."""
import base64,json,pathlib,socket,struct,subprocess,sys,tempfile,time
binary=pathlib.Path(sys.argv[1]).resolve()
assert binary.is_file(), 'usage: python3 smoke_process.py /path/to/host-binary'
def transact(p,m,params=None):
 b=json.dumps({'method':m,'params':params or {}}).encode();p.stdin.write(struct.pack('<I',len(b))+b);p.stdin.flush();h=p.stdout.read(4);assert len(h)==4;size=struct.unpack('<I',h)[0];assert size<10000;return json.loads(p.stdout.read(size))['result']
def launch(cwd):
 p=subprocess.Popen([binary],cwd=cwd,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE);assert transact(p,'init',{'api':1})['api']==1;return p
def action(p,a,step='',value=''):return transact(p,'panel.action',{'action':a,'step':step,'value':value})
def done(p):
 b=b'{"method":"shutdown"}';p.stdin.write(struct.pack('<I',len(b))+b);p.stdin.flush();assert p.wait(4)==0;assert p.stderr.read()==b'';assert not p.stdout.read()
def rss(p):return next(x for x in pathlib.Path(f'/proc/{p.pid}/status').read_text().splitlines() if x.startswith('VmRSS:'))
with tempfile.TemporaryDirectory() as d:
 p=launch(d);print('RPC idle:',rss(p));assert action(p,'import')['prompt']['type']=='password';test='vless://c6f1540c-e385-45b0-878a-083d82ca09c6@1.1.1.1:443?security=reality&sni=front.example.org&fp=chrome&pbk='+base64.urlsafe_b64encode(bytes([1])*32).decode().rstrip('=')+'&type=grpc&serviceName=test';assert 'Сохранено' in action(p,'import','source',test)['message'];print('RPC with listener, no egress:',rss(p));assert set(json.loads(pathlib.Path(d,'profile.json').read_text()))=={'vless','password','enabled'};assert 'SOCKS5 запущен' in action(p,'status')['message'];assert '127.0.0.1:25346' in action(p,'connect')['message'];s=socket.create_connection(('127.0.0.1',25346));s.sendall(b'\x05\x01\x00');assert s.recv(2)==b'\x05\xff';s.close();done(p);p=launch(d);time.sleep(.2);assert 'SOCKS5 запущен' in action(p,'status')['message'];action(p,'stop');done(p);p=launch(d);time.sleep(.1);assert 'Остановлен' in action(p,'status')['message'];action(p,'erase','confirm','УДАЛИТЬ');assert not pathlib.Path(d,'profile.json').exists();done(p);print('PASS: framed API1 import; restart/restore; authenticated-only socket; persistent stop; deletion; stdout protocol; no diagnostic leakage')
